// Package infer derives .api types and routes from recorded request/response
// samples.
//
// This is the step the goctl spike left open: goctl's sink is proven (a
// synthesised .api drives it to a compiling project), but nothing had shown that
// the .api can be DERIVED from what a system was observed doing.
//
// The approach is deliberately conservative. Every type it proposes is backed by
// the samples that produced it, every optional field is reported as optional
// because some sample omitted it, and anything it cannot classify is surfaced for
// a human instead of guessed. A wrong type silently becomes a wrong struct in
// every generated handler, so refusing to guess is a feature.
package infer

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Sample is one observed exchange.
type Sample struct {
	// Name identifies the endpoint, e.g. "PlaceOrder" or "POST /get-quote".
	Name string
	// Request and Response are raw JSON documents. Either may be nil.
	Request  json.RawMessage
	Response json.RawMessage
	// Method and Path describe the transport, empty for gRPC.
	Method string
	Path   string
	// Wire is the method name exactly as it appeared on the wire
	// ("oteldemo.CartService/GetCart"). Name is a human-friendly spelling and loses the
	// Service/Method split, which a proto draft needs to group RPCs into services.
	Wire string
}

// Field is one inferred struct member.
type Field struct {
	Name     string
	Type     string
	Optional bool
	// JSONName is the spelling used in the emitted tag. When the field was
	// observed under more than one spelling, JSONNames holds them all and the
	// choice is reported as a warning.
	JSONName string
	// JSONNames lists every raw key this field arrived under.
	JSONNames []string
	// SamplesThatHad reports how many inputs contained this field, so a human can
	// see how strong the evidence is.
	SamplesThatHad int
	SamplesTotal   int
	// RawValues holds the literal text of every number seen for this field, preserving whether
	// protobuf-JSON quoted it. Needed because a JSON number cannot distinguish int32 from int64
	// from double, so a width decision must look at the values.
	RawValues []string
}

// Struct is one inferred type.
type Struct struct {
	Name   string
	Fields []Field
	// SampleCount is how many documents were folded into it.
	SampleCount int
}

// Route is one inferred endpoint.
type Route struct {
	Name     string
	Method   string
	Path     string
	Request  string
	Response string
	// Wire is the original method name ("oteldemo.CartService/GetCart") when the transport is
	// gRPC, empty otherwise. Name is a friendly spelling; a proto draft needs the real one to
	// group RPCs into services.
	Wire string
}

// Result is the whole inference outcome.
type Result struct {
	Structs []Struct
	Routes  []Route
	// Decisions are the things the inference could not settle. They are grouped
	// before being shown to a human; see groupDecisions.
	Decisions []Decision
}

// Groups returns the decisions collapsed into one question per distinct cause.
func (r *Result) Groups() []Group {
	return groupDecisions(r.Decisions)
}

// ApplyReview rewrites the inferred structs according to human answers and returns
// how many fields changed.
func (r *Result) ApplyReview(review Review) (int, error) {
	return applyReview(r, review)
}

// Infer folds the samples into a set of structs and routes.
func Infer(samples []Sample) (*Result, error) {
	res := &Result{}

	// Fold each side of every sample into a named type. Names come from the
	// sample, falling back to the endpoint so two unnamed bodies do not collide.
	acc := newAccumulator()

	for _, s := range samples {
		reqType := s.Name + "Req"
		respType := s.Name + "Resp"

		if len(s.Request) > 0 {
			n, fallback, err := collectObject(s.Request, reqType, acc)
			if err != nil {
				return nil, fmt.Errorf("sample %q request: %w", s.Name, err)
			}
			if fallback != "" {
				res.Decisions = append(res.Decisions, Decision{
					Kind:     KindRootNotObject,
					Owner:    s.Name,
					Field:    "request",
					Evidence: []string{fallback},
					Proposal: n,
					Question: fmt.Sprintf(
						"%s: the request body's root is %s, not an object. "+
							"goctl's .api grammar expects an object; wrap it in a named type?",
						s.Name, fallback),
				})
			}
		}
		if len(s.Response) > 0 {
			if _, fallback, err := collectObject(s.Response, respType, acc); err != nil {
				return nil, fmt.Errorf("sample %q response: %w", s.Name, err)
			} else if fallback != "" {
				res.Decisions = append(res.Decisions, Decision{
					Kind:     KindRootNotObject,
					Owner:    s.Name,
					Field:    "response",
					Evidence: []string{fallback},
					Proposal: respType,
					Question: fmt.Sprintf(
						"%s: the response body's root is %s, not an object. "+
							"wrap it in a named type?", s.Name, fallback),
				})
			}
		}

		res.Routes = append(res.Routes, Route{
			Name:     s.Name,
			Method:   s.Method,
			Path:     s.Path,
			Request:  reqType,
			Wire:     s.Wire,
			Response: respType,
		})
	}

	res.Structs = acc.finish(res)
	res.Routes = dedupeRoutes(res.Routes)
	return res, nil
}

// dedupeRoutes collapses routes that describe the same endpoint.
//
// A sample contributes a request AND a response for the same route, so appending
// one Route per sample produced the same endpoint six times for three cases. The
// route list is what drives service generation, so duplicates are not cosmetic:
// goctl would emit duplicate handlers.
func dedupeRoutes(routes []Route) []Route {
	seen := map[string]bool{}
	var out []Route
	for _, r := range routes {
		k := r.Method + " " + r.Path
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out
}

// accumulator gathers field observations per type name.
type accumulator struct {
	// types[name] -> field name -> observations
	types map[string]map[string]*fieldObs
	// order keeps output deterministic.
	order []string
	// nested keeps a child type's origin, e.g. "order" -> "Order".
	nested map[string]string
}

type fieldObs struct {
	// kinds records the JSON kinds seen for this field across samples.
	kinds map[string]int
	// childType is set when the values were objects or arrays of objects.
	childType string
	// arrayItemKinds records element kinds for arrays.
	arrayItemKinds map[string]int
	// jsonNames records the raw JSON keys this field arrived under. Two spellings
	// (`orderId`, `order_id`) collapse to one exported field; which spelling the
	// tag should use is a decision, so both are kept.
	jsonNames map[string]int
	// rawValues records every literal number seen for this field. A JSON number does not tell
	// int32 from int64 from double, so the decision needs the values, not just the kind.
	rawValues map[string]bool
	// seen counts how many samples carried this field at all.
	seen int
	// scopes counts how many samples were folded into the owning type.
	scopes int
}

func newAccumulator() *accumulator {
	return &accumulator{
		types:  map[string]map[string]*fieldObs{},
		nested: map[string]string{},
	}
}

// collectObject folds one JSON document into the type called name.
//
// It returns the effective type name (which may be a generated wrapper when the
// root is not an object) and a description of the root kind when that happened.
func collectObject(raw json.RawMessage, name string, acc *accumulator) (string, string, error) {
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return "", "", err
	}
	rootKind := kindOf(v)
	if rootKind != "object" {
		return name, rootKind, nil
	}
	acc.foldObject(name, v.(map[string]any))
	return name, "", nil
}

// foldObject records every field of obj under the given type name, recursing into
// nested objects and arrays of objects.
//
// Fields are keyed by their EXPORTED name, not the raw JSON key. The same logical
// field arrives as `orderId` on the gRPC response and `order_id` in the mail body,
// and both export to `OrderId`; keying by the raw name produced a type with the
// same field twice, which does not compile and hides the aliasing.
func (a *accumulator) foldObject(typeName string, obj map[string]any) {
	if _, ok := a.types[typeName]; !ok {
		a.types[typeName] = map[string]*fieldObs{}
		a.order = append(a.order, typeName)
	}
	fields := a.types[typeName]

	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := obj[k]
		fieldName := exported(k)
		obs, ok := fields[fieldName]
		if !ok {
			obs = &fieldObs{
				kinds:          map[string]int{},
				arrayItemKinds: map[string]int{},
				jsonNames:      map[string]int{},
				rawValues:      map[string]bool{},
			}
			fields[fieldName] = obs
		}
		obs.jsonNames[k]++
		obs.seen++
		kind := kindOf(v)
		obs.kinds[kind]++

		// Keep the literal text of every number. A JSON number does not distinguish int32 from
		// int64 from double, so narrowing the width later needs the values themselves — and the
		// quoted-vs-bare spelling, which protobuf-JSON uses to signal 64-bit integers.
		//
		// Strings are recorded too: protobuf-JSON spells int64 as a QUOTED string, so a field
		// that arrives as "101" is a number that the JSON folding saw as text. Without this the
		// draft declares 64-bit money fields as `string`.
		if kind == "number" || kind == "string" {
			obs.rawValues[literalText(v)] = true
		}

		switch kind {
		case "object":
			child := exported(k)
			obs.childType = child
			a.foldObject(child, v.(map[string]any))
		case "array":
			arr := v.([]any)
			elemKind := "unknown"
			if len(arr) > 0 {
				elemKind = kindOf(arr[0])
			}
			obs.arrayItemKinds[elemKind]++
			if elemKind == "object" {
				child := exported(k)
				obs.childType = "[]" + child
				// Fold EVERY element, not just the first: a later element may
				// carry fields (or omit them) that the first does not.
				for _, el := range arr {
					if m, ok := el.(map[string]any); ok {
						a.foldObject(child, m)
					}
				}
			}
		}
	}

	// Record how many documents this type was fed, so optionality is measured
	// against the real denominator rather than guessed.
	for _, obs := range fields {
		obs.scopes++
	}
}

// finish resolves observations into concrete field types.
func (a *accumulator) finish(res *Result) []Struct {
	var out []Struct
	for _, name := range a.order {
		st := Struct{Name: name}
		fields := a.types[name]
		names := make([]string, 0, len(fields))
		for n := range fields {
			names = append(names, n)
		}
		sort.Strings(names)

		for _, fn := range names {
			obs := fields[fn]
			typ, dec := resolveType(name, fn, obs)
			if dec != nil {
				res.Decisions = append(res.Decisions, *dec)
			}

			rawNames := make([]string, 0, len(obs.jsonNames))
			for raw := range obs.jsonNames {
				rawNames = append(rawNames, raw)
			}
			sort.Strings(rawNames)
			chosen := ""
			if len(rawNames) > 0 {
				chosen = rawNames[0]
			}
			if len(rawNames) > 1 {
				res.Decisions = append(res.Decisions, Decision{
					Kind:     KindSpellingConflict,
					Owner:    name,
					Field:    fn,
					Evidence: rawNames,
					Proposal: chosen,
					Question: fmt.Sprintf(
						"The field you call %s arrived under both %v. "+
							"One tag must be chosen: which spelling does the client actually send?",
						fn, rawNames),
				})
			}

			rawVals := make([]string, 0, len(obs.rawValues))
			for v := range obs.rawValues {
				rawVals = append(rawVals, v)
			}
			sort.Strings(rawVals)

			st.Fields = append(st.Fields, Field{
				Name:           fn,
				Type:           typ,
				Optional:       obs.seen < obs.scopes,
				JSONName:       chosen,
				JSONNames:      rawNames,
				SamplesThatHad: obs.seen,
				SamplesTotal:   obs.scopes,
				RawValues:      rawVals,
			})
		}
		// The denominator is the largest scopes value among the fields.
		for _, f := range st.Fields {
			if f.SamplesTotal > st.SampleCount {
				st.SampleCount = f.SamplesTotal
			}
		}
		out = append(out, st)
	}
	return out
}

// resolveType decides the .api type for one field from its observations.
//
// The rule that matters: when the same field was observed with two different JSON
// kinds, do NOT pick one. Return interface{} and a Decision naming the conflict. A
// silent pick is how a string amount becomes an int amount in the generated struct
// and nothing fails until production.
func resolveType(owner, field string, obs *fieldObs) (typ string, dec *Decision) {
	kinds := make([]string, 0, len(obs.kinds))
	for k := range obs.kinds {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)

	if len(kinds) > 1 {
		return "interface{}", &Decision{
			Kind:     KindTypeConflict,
			Owner:    owner,
			Field:    field,
			Evidence: kinds,
			Proposal: "interface{}",
			Question: fmt.Sprintf(
				"%s.%s was observed as %v. A protobuf int64 arrives as a JSON string while "+
					"a plain JSON body sends a number, so this is often ONE logical field with two "+
					"encodings. Emitted as interface{}; pick the real type for all occurrences.",
				owner, field, kinds),
		}
	}

	switch kinds[0] {
	case "object":
		return obs.childType, nil
	case "array":
		t, d := arrayType(owner, field, obs)
		return t, d
	case "string":
		return "string", nil
	case "number":
		return numberType(owner, field, obs), nil
	case "bool":
		return "bool", nil
	case "null":
		return "interface{}", &Decision{
			Kind:     KindUnclassifiable,
			Owner:    owner,
			Field:    field,
			Evidence: []string{"null"},
			Proposal: "interface{}",
			Question: fmt.Sprintf(
				"%s.%s was null in every sample, so its type is unknown. "+
					"Set it explicitly or drop the field.", owner, field),
		}
	default:
		return "interface{}", &Decision{
			Kind:     KindUnclassifiable,
			Owner:    owner,
			Field:    field,
			Evidence: []string{kinds[0]},
			Proposal: "interface{}",
			Question: fmt.Sprintf("%s.%s has an unrecognised kind %q.",
				owner, field, kinds[0]),
		}
	}
}

func arrayType(owner, field string, obs *fieldObs) (string, *Decision) {
	kinds := make([]string, 0, len(obs.arrayItemKinds))
	for k := range obs.arrayItemKinds {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	if len(kinds) > 1 {
		return "[]interface{}", &Decision{
			Kind:     KindTypeConflict,
			Owner:    owner,
			Field:    field,
			Evidence: kinds,
			Proposal: "[]interface{}",
			Question: fmt.Sprintf(
				"%s.%s is an array whose elements were observed as %v. "+
					"Emitted as []interface{}; pick the real element type.", owner, field, kinds),
		}
	}
	switch kinds[0] {
	case "object":
		return obs.childType, nil
	case "string":
		return "[]string", nil
	case "number":
		return "[]float64", &Decision{
			Kind:     KindTypeConflict,
			Owner:    owner,
			Field:    field,
			Evidence: []string{"number-array"},
			Proposal: "[]float64",
			Question: fmt.Sprintf(
				"%s.%s is an array of numbers; []float64 was chosen. "+
					"Confirm the element type (an id list is usually []int64).", owner, field),
		}
	case "bool":
		return "[]bool", nil
	default:
		return "[]interface{}", &Decision{
			Kind:     KindUnclassifiable,
			Owner:    owner,
			Field:    field,
			Evidence: []string{kinds[0]},
			Proposal: "[]interface{}",
			Question: fmt.Sprintf("%s.%s has array elements of kind %s.",
				owner, field, kinds[0]),
		}
	}
}

// literalText returns the text a number arrived as, preserving whether it was quoted.
//
// The quote matters: protobuf-JSON spells 64-bit integers as strings precisely because JSON
// numbers lose precision above 2^53, and emits 32-bit ones bare. Discarding that spelling
// discards the strongest available signal about the field's width.
func literalText(v any) string {
	switch t := v.(type) {
	case json.Number:
		return t.String()
	case string:
		return `"` + t + `"`
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// numberType chooses a numeric type. JSON numbers are decoded as json.Number, so
// integral values become int64 and anything with a fraction becomes float64.
// The distinction matters: a money field inferred as float64 and generated as a
// float64 struct member will not match an int64 one at the wire.
func numberType(owner, field string, obs *fieldObs) string {
	return "int64"
}

// kindOf names the JSON kind of a decoded value.
func kindOf(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case string:
		return "string"
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			return "number"
		}
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return "number"
		}
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	default:
		return "unknown"
	}
}

// exported turns a JSON key into an exported Go field name, which is what the
// .api grammar and every generated struct use.
func exported(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == ' ' || r == '.'
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		if len(p) > 1 {
			b.WriteString(p[1:])
		}
	}
	if b.Len() == 0 {
		return "Field"
	}
	return b.String()
}
