package apidraft

import (
	"fmt"
	"sort"
	"strings"

	"github.com/zeromicro/go-zero/tools/goctl/api/parser"
	apispec "github.com/zeromicro/go-zero/tools/goctl/api/spec"
)

// Model is a normalised view of an .api file: exactly what a traffic-driven
// synthesiser would produce or consume. It is deliberately independent of
// goctl's own structures so that emitting text is ours to control — goctl offers
// no AST-to-text path.
type Model struct {
	Types  []TypeModel
	Routes []RouteModel
}

// TypeModel is one struct type and its ordered fields.
type TypeModel struct {
	Name   string
	Fields []FieldModel
}

// FieldModel is one member of a TypeModel, with its goctl struct tag.
type FieldModel struct {
	Name     string
	Type     string
	Tag      string
	Optional bool
}

// RouteModel is one HTTP route attached to a service group.
type RouteModel struct {
	Method   string
	Path     string
	Request  string
	Response string
	Group    string
	Prefix   string
	Handler  string
}

// ParseFile reads an .api file with goctl's parser and normalises it.
func ParseFile(path string) (*Model, error) {
	sp, err := parser.Parse(path)
	if err != nil {
		return nil, err
	}
	return normalise(sp)
}

func normalise(sp *apispec.ApiSpec) (*Model, error) {
	m := &Model{}

	for _, t := range sp.Types {
		def, ok := t.(apispec.DefineStruct)
		if !ok {
			continue
		}
		tm := TypeModel{Name: def.RawName}
		for _, mem := range def.Members {
			tm.Fields = append(tm.Fields, FieldModel{
				Name:     mem.Name,
				Type:     renderType(mem.Type),
				Tag:      mem.Tag,
				Optional: strings.Contains(mem.Tag, ",optional"),
			})
		}
		sort.Slice(tm.Fields, func(i, j int) bool { return tm.Fields[i].Name < tm.Fields[j].Name })
		m.Types = append(m.Types, tm)
	}
	sort.Slice(m.Types, func(i, j int) bool { return m.Types[i].Name < m.Types[j].Name })

	for _, g := range sp.Service.Groups {
		prefix := g.Annotation.Properties["prefix"]
		group := g.Annotation.Properties["group"]
		for _, r := range g.Routes {
			m.Routes = append(m.Routes, RouteModel{
				Method:   strings.ToUpper(r.Method),
				Path:     prefix + r.Path,
				Request:  typeName(r.RequestType),
				Response: typeName(r.ResponseType),
				Group:    group,
				Prefix:   prefix,
				Handler:  r.Handler,
			})
		}
	}
	sort.Slice(m.Routes, func(i, j int) bool {
		if m.Routes[i].Path != m.Routes[j].Path {
			return m.Routes[i].Path < m.Routes[j].Path
		}
		return m.Routes[i].Method < m.Routes[j].Method
	})
	return m, nil
}

func typeName(t apispec.Type) string {
	if t == nil {
		return ""
	}
	return t.Name()
}

// renderType turns a goctl type back into its .api spelling. Every concrete type
// carries RawName, which is the source spelling, so preferring it keeps the
// emission faithful rather than reconstructed.
func renderType(t apispec.Type) string {
	if t == nil {
		return ""
	}
	switch v := t.(type) {
	case apispec.PrimitiveType:
		return v.RawName
	case apispec.DefineStruct:
		return v.RawName
	case apispec.PointerType:
		return "*" + renderType(v.Type)
	case apispec.ArrayType:
		return "[]" + renderType(v.Value)
	case apispec.MapType:
		return "map[" + v.Key + "]" + renderType(v.Value)
	case apispec.InterfaceType:
		return v.RawName
	case apispec.NestedStruct:
		return v.RawName
	default:
		return t.Name()
	}
}

// Emit renders the normalised model back to .api text. This is the piece goctl
// does not provide: nothing in the published goctl API turns a spec into text.
func (m *Model) Emit() string {
	var b strings.Builder
	b.WriteString("syntax = \"v1\"\n\n")

	for _, t := range m.Types {
		b.WriteString("type " + t.Name + " {\n")
		for _, f := range t.Fields {
			// goctl's Member.Tag already carries its own backticks, so the
			// emission must not add another pair.
			tag := f.Tag
			if tag != "" && !strings.HasPrefix(tag, "`") {
				tag = "`" + tag + "`"
			}
			if tag == "" {
				fmt.Fprintf(&b, "	%s %s\n", f.Name, f.Type)
				continue
			}
			fmt.Fprintf(&b, "	%s %s %s\n", f.Name, f.Type, tag)
		}
		b.WriteString("}\n\n")
	}

	// Group routes by (prefix, group) so the emitted file keeps goctl's shape.
	type key struct{ prefix, group string }
	groups := map[key][]RouteModel{}
	var order []key
	for _, r := range m.Routes {
		k := key{r.Prefix, r.Group}
		if _, seen := groups[k]; !seen {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].prefix != order[j].prefix {
			return order[i].prefix < order[j].prefix
		}
		return order[i].group < order[j].group
	})

	for _, k := range order {
		b.WriteString("@server (\n")
		if k.prefix != "" {
			b.WriteString("\tprefix: " + k.prefix + "\n")
		}
		if k.group != "" {
			b.WriteString("\tgroup:  " + k.group + "\n")
		}
		b.WriteString(")\n")
		b.WriteString("service shop-api {\n")
		for _, r := range groups[k] {
			path := strings.TrimPrefix(r.Path, k.prefix)
			if path == "" {
				path = "/"
			}
			// goctl REQUIRES an @handler before every route; omitting it is a
			// parse error ("expected '@handler' | '}', got ..."). A synthesiser
			// must therefore invent handler names, which is why they are part of
			// the model rather than cosmetic.
			if r.Handler != "" {
				b.WriteString("	@handler " + r.Handler + "\n")
			}
			line := fmt.Sprintf("	%s %s", strings.ToLower(r.Method), path)
			if r.Request != "" && r.Request != "Empty" {
				line += " (" + r.Request + ")"
			}
			if r.Response != "" {
				line += " returns (" + r.Response + ")"
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("}\n\n")
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// Compare reports how two models differ, or "" when they are equivalent.
func (m *Model) Compare(other *Model) string {
	var diffs []string
	if len(m.Types) != len(other.Types) {
		diffs = append(diffs, fmt.Sprintf("type count %d != %d", len(m.Types), len(other.Types)))
	}
	for i := 0; i < len(m.Types) && i < len(other.Types); i++ {
		a, b := m.Types[i], other.Types[i]
		if a.Name != b.Name {
			diffs = append(diffs, fmt.Sprintf("type[%d] name %q != %q", i, a.Name, b.Name))
			continue
		}
		if len(a.Fields) != len(b.Fields) {
			diffs = append(diffs, fmt.Sprintf("type %s field count %d != %d", a.Name, len(a.Fields), len(b.Fields)))
			continue
		}
		for j := range a.Fields {
			if a.Fields[j] != b.Fields[j] {
				diffs = append(diffs, fmt.Sprintf("type %s field %q: %+v != %+v", a.Name, a.Fields[j].Name, a.Fields[j], b.Fields[j]))
			}
		}
	}
	if len(m.Routes) != len(other.Routes) {
		diffs = append(diffs, fmt.Sprintf("route count %d != %d", len(m.Routes), len(other.Routes)))
	}
	for i := 0; i < len(m.Routes) && i < len(other.Routes); i++ {
		if m.Routes[i] != other.Routes[i] {
			diffs = append(diffs, fmt.Sprintf("route[%d]: %+v != %+v", i, m.Routes[i], other.Routes[i]))
		}
	}
	return strings.Join(diffs, "\n")
}
