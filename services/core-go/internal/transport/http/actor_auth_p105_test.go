package httptransport

import (
	"encoding/json"
	"testing"
)

func TestP105FromClaim(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "plain string", raw: `"P.105/90001/26"`, want: "P.105/90001/26"},
		{name: "single-element array", raw: `["P.105/14820/19"]`, want: "P.105/14820/19"},
		{name: "whitespace trimmed", raw: `"  P.105/14820/19  "`, want: "P.105/14820/19"},
		{name: "missing claim", raw: ``, want: ""},
		{name: "json null", raw: `null`, want: ""},
		{name: "two different rolls", raw: `["P.105/14820/19","P.105/14821/19"]`, want: ""},
		{name: "array with empty element", raw: `[""]`, want: ""},
		{name: "missing dot in prefix", raw: `"P105/14820/19"`, want: ""},
		{name: "one-digit year", raw: `"P.105/14820/9"`, want: ""},
		{name: "too short roll", raw: `"P.105/123/19"`, want: ""},
		{name: "non-string array", raw: `[14820]`, want: ""},
		{name: "bare number", raw: `14820`, want: ""},
		{name: "object", raw: `{"value":"P.105/14820/19"}`, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := p105FromClaim(json.RawMessage(tc.raw)); got != tc.want {
				t.Fatalf("p105FromClaim(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
