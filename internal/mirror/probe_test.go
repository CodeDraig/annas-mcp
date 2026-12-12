package mirror

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestPublicSearchProbeDistinguishesVerification(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		status    int
		body      string
		challenge bool
		fails     bool
	}{
		{"working", 200, `<form class="js-search-form"></form>`, false, false},
		{"verifying", 403, "<title>DDoS-Guard Verification</title>", true, false},
		{"forbidden", 403, "<title>Forbidden</title>", false, true},
		{"unrelated", 200, "<title>Home</title><script>const selector = '.js-search-form'</script>", false, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				want := BookSearchFilters()["content"]
				if req.URL.Path != "/search" || !slices.Equal(req.URL.Query()["content"], want) || req.URL.Query().Has("key") {
					t.Errorf("unexpected probe request %s", req.URL)
				}
				return &http.Response{StatusCode: scenario.status, Body: io.NopCloser(strings.NewReader(scenario.body)), Request: req}, nil
			})}
			got, err := NewResolver(client, "", nil).ProbeSearch(context.Background(), "annas-archive.test")
			if got.HTTPStatus != scenario.status || got.VerificationRequired != scenario.challenge || (err != nil) != scenario.fails {
				t.Fatalf("probe %+v, error %v", got, err)
			}
		})
	}
}
