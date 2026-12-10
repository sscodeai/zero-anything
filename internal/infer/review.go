package infer

import (
	"fmt"
	"sort"
	"strings"
)

// Decision is one thing the inference could not settle on its own.
//
// It is a structure rather than a message because decisions repeat: a currency
// fork appears once per struct that contains a currency, so seven samples produced
// eleven decisions of only four distinct KINDS. A reviewer facing eleven rows reads
// none of them; a reviewer facing four questions grouped by cause can answer them.
type Decision struct {
	// Kind names the class of problem, and is what decisions are grouped by.
	Kind DecisionKind
	// Owner and Field locate the occurrence, e.g. "Order" / "OrderId".
	Owner string
	Field string
	// Evidence is what was observed: the competing spellings or JSON kinds.
	Evidence []string
	// Proposal is what the tool chose absent a human answer.
	Proposal string
	// Question is the single thing a human must decide.
	Question string
}

// DecisionKind is a closed set: grouping by a free-text key would fragment.
type DecisionKind string

const (
	// KindSpellingConflict: one logical field arrived under two JSON spellings.
	KindSpellingConflict DecisionKind = "spelling-conflict"
	// KindTypeConflict: one field arrived with two JSON kinds (e.g. string and
	// number for a protobuf int64).
	KindTypeConflict DecisionKind = "type-conflict"
	// KindUnclassifiable: the value carried no usable type information.
	KindUnclassifiable DecisionKind = "unclassifiable"
	// KindRootNotObject: a body's root was not a JSON object.
	KindRootNotObject DecisionKind = "root-not-object"
)

// Group is one question presented to a human, covering every occurrence of the
// same decision kind with the same evidence.
type Group struct {
	Kind DecisionKind
	// Evidence is the shared evidence that defines the group.
	Evidence []string
	// Question is asked once.
	Question string
	// Proposal is the default answer, applied to the whole group if accepted.
	Proposal string
	// Occurrences lists every type.field this group covers.
	Occurrences []string
	// Decisions holds the individual occurrences.
	Decisions []Decision
}

// groupDecisions collapses decisions into one question per distinct cause.
//
// The first version grouped on (kind, exact evidence) and still produced nine
// groups from eleven occurrences, because every spelling conflict involves a
// different pair of names. That is the wrong granularity: all nine are the SAME
// cause — one client sends camelCase and another sends snake_case — and a reviewer
// answers it once.
//
// So spelling conflicts group by the DETECTED CONVENTION PAIR, and every other kind
// groups by (kind, evidence). The answer then applies to the whole class.
func groupDecisions(decisions []Decision) []Group {
	type key struct {
		kind DecisionKind
		ev   string
	}
	buckets := map[key]*Group{}
	var order []key

	for _, d := range decisions {
		k := groupKey(d)
		g, ok := buckets[k]
		if !ok {
			g = &Group{
				Kind:     d.Kind,
				Evidence: evidenceFor(d),
				Question: d.Question,
				Proposal: d.Proposal,
			}
			if d.Kind == KindSpellingConflict {
				g.Question = spellingQuestion(d)
			}
			buckets[k] = g
			order = append(order, k)
		}
		g.Occurrences = append(g.Occurrences, d.Owner+"."+d.Field)
		g.Decisions = append(g.Decisions, d)
	}

	out := make([]Group, 0, len(order))
	for _, k := range order {
		g := buckets[k]
		sort.Strings(g.Occurrences)
		out = append(out, *g)
	}
	// Stable, readable order: most frequent cause first.
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i].Occurrences) != len(out[j].Occurrences) {
			return len(out[i].Occurrences) > len(out[j].Occurrences)
		}
		return string(out[i].Kind) < string(out[j].Kind)
	})
	return out
}

// groupKey decides what makes two decisions the same question.
func groupKey(d Decision) struct {
	kind DecisionKind
	ev   string
} {
	k := struct {
		kind DecisionKind
		ev   string
	}{kind: d.Kind}
	if d.Kind == KindSpellingConflict && len(d.Evidence) == 2 {
		// Group by the CONVENTION PAIR, e.g. (camelCase, snake_case), not by the
		// literal field names. Every such conflict has the same answer.
		k.ev = conventionPair(d.Evidence[0], d.Evidence[1])
		return k
	}
	ev := append([]string(nil), d.Evidence...)
	sort.Strings(ev)
	k.ev = strings.Join(ev, "\x00")
	return k
}

// conventionPair names the casing convention of each spelling, in a canonical order.
func conventionPair(a, b string) string {
	ca, cb := casing(a), casing(b)
	if ca > cb {
		ca, cb = cb, ca
	}
	return ca + "<>" + cb
}

// casing classifies a JSON key's style.
func casing(s string) string {
	switch {
	case strings.Contains(s, "_"):
		return "snake_case"
	case s != "" && s == strings.ToUpper(s[:1])+s[1:] && !strings.Contains(s, "_"):
		return "PascalCase"
	default:
		return "camelCase"
	}
}

// evidenceFor lists the evidence in a form the review sheet can match on.
func evidenceFor(d Decision) []string {
	if d.Kind == KindSpellingConflict && len(d.Evidence) == 2 {
		return []string{conventionPair(d.Evidence[0], d.Evidence[1])}
	}
	ev := append([]string(nil), d.Evidence...)
	sort.Strings(ev)
	return ev
}

// spellingQuestion asks the group's real question once, naming the conventions
// rather than every field.
func spellingQuestion(d Decision) string {
	a, b := d.Evidence[0], d.Evidence[1]
	ca, cb := casing(a), casing(b)
	return fmt.Sprintf(
		"The same fields arrive as %s (%q) and as %s (%q) depending on which client sent them. "+
			"Only one tag can be emitted. Which convention does the client of THIS api use?",
		ca, a, cb, b)
}

// Answer is a human's reply to one group.
//
// Only two shapes are needed in practice: keep the proposal, or override it with a
// chosen value that then applies to every occurrence in the group.
type Answer struct {
	Kind     DecisionKind `json:"kind"`
	Evidence []string     `json:"evidence"`
	// Chosen is the human's pick. Empty means "keep the proposal".
	Chosen string `json:"chosen,omitempty"`
	// Skip leaves the group's proposal in place and records that it was reviewed.
	Skip bool `json:"skip,omitempty"`
}

// Review is the set of answers for one run.
type Review struct {
	Answers []Answer `json:"answers"`
}

// applyReview rewrites the inferred structs according to the answers.
//
// This is the part that makes the draft actionable: accepting a group's proposal is
// a no-op, while overriding it (say, choosing "snake_case" for the spelling class)
// must change the emitted tag on EVERY occurrence in that class, not just the one a
// reviewer was looking at.
func applyReview(res *Result, review Review) (changed int, err error) {
	// Index answers by the same key the grouping used, so a class answer reaches
	// every member of that class.
	spellingAnswer := map[string]Answer{}
	typeAnswer := map[string]Answer{}
	for _, a := range review.Answers {
		ev := append([]string(nil), a.Evidence...)
		sort.Strings(ev)
		switch a.Kind {
		case KindSpellingConflict:
			spellingAnswer[strings.Join(ev, "\x00")] = a
		default:
			typeAnswer[string(a.Kind)+"\x00"+strings.Join(ev, "\x00")] = a
		}
	}

	for gi := range res.Structs {
		st := &res.Structs[gi]
		for fi := range st.Fields {
			f := &st.Fields[fi]

			// Spelling: the answer names a CONVENTION, and every field in that
			// class must switch to the spelling matching it.
			if len(f.JSONNames) > 1 {
				var pair string
				if len(f.JSONNames) == 2 {
					pair = conventionPair(f.JSONNames[0], f.JSONNames[1])
				}
				if a, ok := spellingAnswer[pair]; ok && a.Chosen != "" {
					wanted := a.Chosen
					// Accept either a convention name or a literal spelling.
					target := ""
					for _, name := range f.JSONNames {
						if name == wanted || casing(name) == wanted {
							target = name
							break
						}
					}
					if target == "" {
						return changed, fmt.Errorf(
							"answer %q matches no observed spelling of %s.%s (%v)",
							wanted, st.Name, f.Name, f.JSONNames)
					}
					if f.JSONName != target {
						f.JSONName = target
						changed++
					}
				}
			}

			// Type: the answer replaces the placeholder for every field sharing
			// the same observed kinds.
			if f.Type == "interface{}" {
				kinds := observedKinds(res, st.Name, f.Name)
				if len(kinds) > 0 {
					k := string(KindTypeConflict) + "\x00" + strings.Join(kinds, "\x00")
					if a, ok := typeAnswer[k]; ok && a.Chosen != "" {
						if f.Type != a.Chosen {
							f.Type = a.Chosen
							changed++
						}
					}
				}
			}
		}
	}
	return changed, nil
}

// observedKinds recovers the JSON kinds recorded for a field, for grouping.
// The Result carries them through Decision evidence, so this reads from there.
func observedKinds(res *Result, owner, field string) []string {
	for _, d := range res.Decisions {
		if d.Owner == owner && d.Field == field && d.Kind == KindTypeConflict {
			ev := append([]string(nil), d.Evidence...)
			sort.Strings(ev)
			return ev
		}
	}
	return nil
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
