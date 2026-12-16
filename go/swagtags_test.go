package apicore

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The swag enums tags are written inline; this test keeps them in step with
// the Go constants and the generated catalog so docs cannot drift.
func TestSwagEnumTagsMatchConstants(t *testing.T) {
	outcomes := strings.Join([]string{string(OutcomeSuccess), string(OutcomePartial), string(OutcomeFailure)}, ",")
	severities := strings.Join([]string{string(SeverityError), string(SeverityWarning), string(SeverityNotice), string(SeverityDeprecation), string(SeverityTrace)}, ",")
	enumTag := func(v any, field string) string {
		f, ok := reflect.TypeOf(v).FieldByName(field)
		if !ok {
			t.Fatalf("%T has no field %s", v, field)
		}
		return f.Tag.Get("enums")
	}
	for _, v := range []any{Envelope{}, Typed[int]{}, BatchItem{}, TypedBatchItem[int]{}} {
		if got := enumTag(v, "Outcome"); got != outcomes {
			t.Errorf("%T.Outcome enums %q, want %q", v, got, outcomes)
		}
	}
	if got := enumTag(Problem{}, "Severity"); got != severities {
		t.Errorf("Problem.Severity enums %q, want %q", got, severities)
	}
	// Every catalog category must be listed in the Category enum.
	listed := map[string]bool{}
	for _, c := range strings.Split(enumTag(Problem{}, "Category"), ",") {
		listed[c] = true
	}
	var missing []string
	for code := range Codes {
		if c := strings.SplitN(code, ".", 2)[0]; !listed[c] {
			missing = append(missing, c)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("Category enums missing catalog categories %v", missing)
	}
}
