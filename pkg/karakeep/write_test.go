package karakeep_test

import (
	"net/http"
	"testing"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/pkg/karakeep"
)

// Every write is checked by what it actually sent, because the difference
// between archiving something and deleting it is a method and a path.
func TestWritesSendWhatKarakeepExpects(t *testing.T) {
	tests := []struct {
		name   string
		do     func(t *testing.T, client *karakeep.Client) error
		method string
		path   string
		body   map[string]any
	}{
		{
			name: "saving a link",
			do: func(t *testing.T, c *karakeep.Client) error {
				_, err := c.Save(t.Context(), "https://example.com/new", "")
				return err
			},
			method: http.MethodPost,
			path:   "/api/v1/bookmarks",
			body:   map[string]any{"type": "link", "url": "https://example.com/new", "source": "api"},
		},
		{
			name:   "archiving",
			do:     func(t *testing.T, c *karakeep.Client) error { return c.Archive(t.Context(), "bkboth", true) },
			method: http.MethodPatch,
			path:   "/api/v1/bookmarks/bkboth",
			body:   map[string]any{"archived": true},
		},
		{
			name:   "bringing one back",
			do:     func(t *testing.T, c *karakeep.Client) error { return c.Archive(t.Context(), "bkboth", false) },
			method: http.MethodPatch,
			path:   "/api/v1/bookmarks/bkboth",
			body:   map[string]any{"archived": false},
		},
		{
			name: "annotating",
			do: func(t *testing.T, c *karakeep.Client) error {
				return c.Annotate(t.Context(), "bkboth", "read this first")
			},
			method: http.MethodPatch,
			path:   "/api/v1/bookmarks/bkboth",
			body:   map[string]any{"note": "read this first"},
		},
		{
			name:   "filing",
			do:     func(t *testing.T, c *karakeep.Client) error { return c.File(t.Context(), "l1work", "bkboth") },
			method: http.MethodPut,
			path:   "/api/v1/lists/l1work/bookmarks/bkboth",
		},
		{
			name:   "unfiling",
			do:     func(t *testing.T, c *karakeep.Client) error { return c.Unfile(t.Context(), "l1work", "bkboth") },
			method: http.MethodDelete,
			path:   "/api/v1/lists/l1work/bookmarks/bkboth",
		},
		{
			name:   "deleting",
			do:     func(t *testing.T, c *karakeep.Client) error { return c.Delete(t.Context(), "bkboth") },
			method: http.MethodDelete,
			path:   "/api/v1/bookmarks/bkboth",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFake(t)
			if err := test.do(t, f.client()); err != nil {
				t.Fatalf("%s: %v", test.name, err)
			}

			last := f.calls[len(f.calls)-1]
			if last.method != test.method || last.path != test.path {
				t.Fatalf("sent %s %s, want %s %s", last.method, last.path, test.method, test.path)
			}
			for field, want := range test.body {
				if last.body[field] != want {
					t.Errorf("body[%q] = %v, want %v", field, last.body[field], want)
				}
			}
		})
	}
}

// This plugin reads attachedBy to tell curation from machine noise, so a tag it
// attaches has to land on the side it keeps (ADR-0002).
func TestTaggingAttachesAsAPersonRatherThanAsTheTagger(t *testing.T) {
	f := newFake(t)
	if err := f.client().Tag(t.Context(), "bkboth", []string{"Homelab", " Reading "}); err != nil {
		t.Fatalf("Tag: %v", err)
	}

	last := f.calls[len(f.calls)-1]
	if last.method != http.MethodPost || last.path != "/api/v1/bookmarks/bkboth/tags" {
		t.Fatalf("sent %s %s, want a POST to the bookmark's tags", last.method, last.path)
	}

	attached, _ := last.body["tags"].([]any)
	if len(attached) != 2 {
		t.Fatalf("attached %d tags, want both, with the whitespace trimmed off the second", len(attached))
	}

	for _, one := range attached {
		tag, _ := one.(map[string]any)
		if tag["attachedBy"] != "human" {
			t.Errorf("%v was attached by %v, want human: this plugin discards what the tagger attached", tag["tagName"], tag["attachedBy"])
		}
	}
	if first, _ := attached[0].(map[string]any); first["tagName"] != "Homelab" {
		t.Errorf("first tag = %v, want Homelab", first["tagName"])
	}
	if second, _ := attached[1].(map[string]any); second["tagName"] != "Reading" {
		t.Errorf("second tag = %v, want the trimmed name", second["tagName"])
	}
}

// Naming nothing to tag is a mistake worth saying out loud, because a request
// that changes nothing looks exactly like one that worked.
func TestTaggingNothingIsRefused(t *testing.T) {
	f := newFake(t)
	before := len(f.calls)

	if err := f.client().Tag(t.Context(), "bkboth", []string{"", "   "}); err == nil {
		t.Fatal("accepted a tag request naming no tags")
	}
	if len(f.calls) != before {
		t.Error("sent a request anyway")
	}
}

// A URL that cannot be parsed is refused here rather than by Karakeep, so the
// message names the argument instead of a status code.
func TestSavingSomethingThatIsNotAURLIsRefused(t *testing.T) {
	f := newFake(t)
	if _, err := f.client().Save(t.Context(), "not a url", ""); err == nil {
		t.Fatal("accepted something that is not a URL")
	}
	if len(f.calls) != 0 {
		t.Error("reached Karakeep with it anyway")
	}
}

// A 404 from check-url means "not saved yet", which is an answer. Treating it
// as a failure would make every first save look like an outage.
func TestSavedTellsAbsenceApartFromFailure(t *testing.T) {
	client := newFake(t).client()

	found, err := client.Saved(t.Context(), "https://example.com/both")
	if err != nil {
		t.Fatalf("Saved: %v", err)
	}
	if found == nil || found.ID != "bkboth" {
		t.Errorf("found %v, want the bookmark Karakeep already has", found)
	}

	missing, err := client.Saved(t.Context(), "https://example.com/never")
	if err != nil {
		t.Fatalf("a URL Karakeep does not have is an answer, not an error: %v", err)
	}
	if missing != nil {
		t.Errorf("found %v for a URL nothing has saved", missing)
	}
}
