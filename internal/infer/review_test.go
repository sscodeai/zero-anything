package infer

import (
	"reflect"
	"strings"
	"testing"
)

func TestCasingClassifiesJSONKeys(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"snake_case", "snake_case"},
		{"order_id", "snake_case"},
		{"PascalCase", "PascalCase"},
		{"Order", "PascalCase"},
		{"camelCase", "camelCase"},
		{"orderId", "camelCase"},
		{"", "camelCase"},
	}
	for _, tt := range tests {
		if got := casing(tt.in); got != tt.want {
			t.Errorf("casing(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestConventionPairIsSymmetricAndCanonical(t *testing.T) {
	a := conventionPair("order_id", "orderId")
	b := conventionPair("orderId", "order_id")
	if a != b {
		t.Fatalf("conventionPair not symmetric: %q vs %q", a, b)
	}
	if a != "camelCase<>snake_case" {
		t.Fatalf("conventionPair = %q, want camelCase<>snake_case", a)
	}
	if got := conventionPair("Name", "name"); got != "PascalCase<>camelCase" {
		t.Fatalf("conventionPair Pascal/camel = %q", got)
	}
}

func TestEvidenceForNormalisesWithoutMutatingInput(t *testing.T) {
	spelling := Decision{Kind: KindSpellingConflict, Evidence: []string{"order_id", "orderId"}}
	if got := evidenceFor(spelling); !reflect.DeepEqual(got, []string{"camelCase<>snake_case"}) {
		t.Fatalf("evidenceFor spelling = %v", got)
	}

	conflict := Decision{Kind: KindTypeConflict, Evidence: []string{"string", "number"}}
	got := evidenceFor(conflict)
	if !reflect.DeepEqual(got, []string{"number", "string"}) {
		t.Fatalf("evidenceFor type conflict = %v", got)
	}
	if !reflect.DeepEqual(conflict.Evidence, []string{"string", "number"}) {
		t.Fatalf("evidenceFor mutated its input: %v", conflict.Evidence)
	}
}

func TestSpellingQuestionNamesBothConventions(t *testing.T) {
	q := spellingQuestion(Decision{Kind: KindSpellingConflict, Evidence: []string{"order_id", "orderId"}})
	for _, want := range []string{"snake_case", "camelCase", "order_id", "orderId", "Which convention"} {
		if !strings.Contains(q, want) {
			t.Fatalf("question missing %q: %s", want, q)
		}
	}
}

func TestGroupDecisionsCollapsesElevenConflictsIntoTwoQuestions(t *testing.T) {
	pairs := [][2]string{
		{"orderId", "order_id"},
		{"shippingTrackingId", "shipping_tracking_id"},
		{"transactionId", "transaction_id"},
		{"productId", "product_id"},
		{"userId", "user_id"},
		{"itemId", "item_id"},
		{"cartId", "cart_id"},
		{"addressId", "address_id"},
		{"paymentId", "payment_id"},
	}
	var decisions []Decision
	for i, p := range pairs {
		decisions = append(decisions, Decision{
			Kind:     KindSpellingConflict,
			Owner:    "Type" + string(rune('A'+i)),
			Field:    "Field",
			Evidence: []string{p[0], p[1]},
			Proposal: p[0],
			Question: "unused",
		})
	}
	decisions = append(decisions,
		Decision{Kind: KindTypeConflict, Owner: "Cost", Field: "Units", Evidence: []string{"string", "number"}, Proposal: "interface{}"},
		Decision{Kind: KindTypeConflict, Owner: "Cost", Field: "Nanos", Evidence: []string{"number", "string"}, Proposal: "interface{}"},
	)

	groups := groupDecisions(decisions)
	if len(groups) != 2 {
		t.Fatalf("got %d groups from 11 decisions, want 2: %+v", len(groups), groups)
	}
	spelling, conflict := groups[0], groups[1]
	if spelling.Kind != KindSpellingConflict || len(spelling.Occurrences) != 9 {
		t.Fatalf("first group = kind %q, %d occurrences", spelling.Kind, len(spelling.Occurrences))
	}
	if !reflect.DeepEqual(spelling.Evidence, []string{"camelCase<>snake_case"}) {
		t.Fatalf("spelling evidence = %v", spelling.Evidence)
	}
	if !strings.Contains(spelling.Question, "snake_case") || !strings.Contains(spelling.Question, "camelCase") {
		t.Fatalf("spelling question not regenerated: %q", spelling.Question)
	}
	if spelling.Occurrences[0] != "TypeA.Field" || !isSortedStrings(spelling.Occurrences) {
		t.Fatalf("occurrences not sorted: %v", spelling.Occurrences)
	}
	if conflict.Kind != KindTypeConflict || len(conflict.Occurrences) != 2 {
		t.Fatalf("second group = %+v", conflict)
	}
	if !reflect.DeepEqual(conflict.Evidence, []string{"number", "string"}) {
		t.Fatalf("type conflict evidence = %v", conflict.Evidence)
	}
	if conflict.Occurrences[0] != "Cost.Nanos" {
		t.Fatalf("type occurrences = %v", conflict.Occurrences)
	}
}

func TestGroupDecisionsHonoursEvidenceForNonSpellingKinds(t *testing.T) {
	decisions := []Decision{
		{Kind: KindUnclassifiable, Owner: "A", Field: "X", Evidence: []string{"null"}},
		{Kind: KindUnclassifiable, Owner: "B", Field: "Y", Evidence: []string{"null"}},
		{Kind: KindUnclassifiable, Owner: "C", Field: "Z", Evidence: []string{"array"}},
	}
	groups := groupDecisions(decisions)
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2", len(groups))
	}
	if got := groups[0].Occurrences; !reflect.DeepEqual(got, []string{"A.X", "B.Y"}) {
		t.Fatalf("largest group occurrences = %v", got)
	}
	if got := groups[1].Occurrences; !reflect.DeepEqual(got, []string{"C.Z"}) {
		t.Fatalf("second group occurrences = %v", got)
	}
}

func TestApplyReviewRewritesEveryOccurrenceOfAGroup(t *testing.T) {
	res := reviewFixture()
	review := Review{Answers: []Answer{
		{Kind: KindSpellingConflict, Evidence: []string{"camelCase<>snake_case"}, Chosen: "snake_case"},
		{Kind: KindTypeConflict, Evidence: []string{"number", "string"}, Chosen: "string"},
	}}

	changed, err := applyReview(res, review)
	if err != nil {
		t.Fatalf("applyReview: %v", err)
	}
	if changed != 4 {
		t.Fatalf("changed = %d, want 4", changed)
	}
	if got := res.Structs[0].Fields[0].JSONName; got != "order_id" {
		t.Fatalf("Order.OrderId JSONName = %q, want order_id", got)
	}
	if got := res.Structs[0].Fields[1].JSONName; got != "shipping_tracking_id" {
		t.Fatalf("Order.ShippingTrackingId JSONName = %q", got)
	}
	if got := res.Structs[0].Fields[2].Type; got != "string" {
		t.Fatalf("Order.Total Type = %q, want string", got)
	}
	if got := res.Structs[1].Fields[0].Type; got != "string" {
		t.Fatalf("Item.Total Type = %q, want string", got)
	}
	if got := res.Structs[1].Fields[1].JSONName; got != "old" {
		t.Fatalf("unrelated field changed: %q", got)
	}

	groups := res.Groups()
	if len(groups) != 2 {
		t.Fatalf("Result.Groups() = %d, want 2", len(groups))
	}
}

func TestApplyReviewAcceptsConventionName(t *testing.T) {
	res := reviewFixture()
	changed, err := applyReview(res, Review{Answers: []Answer{
		{Kind: KindSpellingConflict, Evidence: []string{"camelCase<>snake_case"}, Chosen: "camelCase"},
	}})
	if err != nil {
		t.Fatalf("applyReview: %v", err)
	}
	if changed != 0 {
		t.Fatalf("changed = %d, want 0 (already camelCase)", changed)
	}
	if got := res.Structs[0].Fields[0].JSONName; got != "orderId" {
		t.Fatalf("order JSONName = %q, want orderId", got)
	}
	if got := res.Structs[0].Fields[1].JSONName; got != "shippingTrackingId" {
		t.Fatalf("shipping JSONName = %q, want shippingTrackingId", got)
	}
}

func TestApplyReviewRejectsUnknownSpellingAnswer(t *testing.T) {
	res := reviewFixture()
	_, err := applyReview(res, Review{Answers: []Answer{
		{Kind: KindSpellingConflict, Evidence: []string{"camelCase<>snake_case"}, Chosen: "kebab-case"},
	}})
	if err == nil {
		t.Fatal("unknown spelling answer succeeded, want error")
	}
	if !strings.Contains(err.Error(), "matches no observed spelling") {
		t.Fatalf("error = %v", err)
	}
}

func TestApplyReviewNoOpWhenChosenEmpty(t *testing.T) {
	res := reviewFixture()
	changed, err := applyReview(res, Review{Answers: []Answer{
		{Kind: KindSpellingConflict, Evidence: []string{"camelCase<>snake_case"}},
		{Kind: KindTypeConflict, Evidence: []string{"number", "string"}},
	}})
	if err != nil {
		t.Fatalf("applyReview: %v", err)
	}
	if changed != 0 {
		t.Fatalf("changed = %d, want 0", changed)
	}
}

func TestObservedKindsReturnsSortedEvidence(t *testing.T) {
	res := &Result{Decisions: []Decision{
		{Kind: KindTypeConflict, Owner: "Cost", Field: "Units", Evidence: []string{"string", "number"}},
		{Kind: KindSpellingConflict, Owner: "Cost", Field: "Units", Evidence: []string{"a", "b"}},
	}}
	got := observedKinds(res, "Cost", "Units")
	if !reflect.DeepEqual(got, []string{"number", "string"}) {
		t.Fatalf("observedKinds = %v", got)
	}
	if got[0] != "number" {
		t.Fatalf("observedKinds did not sort: %v", got)
	}
	if got := observedKinds(res, "Cost", "Missing"); got != nil {
		t.Fatalf("observedKinds missing = %v, want nil", got)
	}
}

func reviewFixture() *Result {
	return &Result{
		Structs: []Struct{
			{Name: "Order", Fields: []Field{
				{Name: "OrderId", Type: "string", JSONName: "orderId", JSONNames: []string{"orderId", "order_id"}},
				{Name: "ShippingTrackingId", Type: "string", JSONName: "shippingTrackingId", JSONNames: []string{"shippingTrackingId", "shipping_tracking_id"}},
				{Name: "Total", Type: "interface{}", JSONName: "total", JSONNames: []string{"total"}},
			}},
			{Name: "Item", Fields: []Field{
				{Name: "Total", Type: "interface{}", JSONName: "total", JSONNames: []string{"total"}},
				{Name: "Old", Type: "string", JSONName: "old", JSONNames: []string{"old"}},
			}},
		},
		Decisions: []Decision{
			{Kind: KindSpellingConflict, Owner: "Order", Field: "OrderId", Evidence: []string{"orderId", "order_id"}},
			{Kind: KindSpellingConflict, Owner: "Order", Field: "ShippingTrackingId", Evidence: []string{"shippingTrackingId", "shipping_tracking_id"}},
			{Kind: KindTypeConflict, Owner: "Order", Field: "Total", Evidence: []string{"string", "number"}},
			{Kind: KindTypeConflict, Owner: "Item", Field: "Total", Evidence: []string{"number", "string"}},
		},
	}
}

func isSortedStrings(ss []string) bool {
	for i := 1; i < len(ss); i++ {
		if ss[i-1] > ss[i] {
			return false
		}
	}
	return true
}
