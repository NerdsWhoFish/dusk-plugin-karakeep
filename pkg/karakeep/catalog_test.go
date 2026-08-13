package karakeep_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/NerdsWhoFish/dusk-plugin-sdk/conformance"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/pkg/karakeep"
)

// The fixture is shaped the way Karakeep answers: lists nest through parentId,
// and every tag says whether a person or the AI tagger attached it.
const (
	rootList    = "l0root"
	workList    = "l1work"
	deepList    = "l2deep"
	outsideList = "l3away"
)

const lists = `{"lists":[
  {"id":"l0root","name":"Dusk","parentId":"","icon":"📁"},
  {"id":"l1work","name":"Work","parentId":"l0root","icon":"🚀","description":"Order: 1"},
  {"id":"l2deep","name":"Runbooks","parentId":"l1work"},
  {"id":"l3away","name":"Everything else","parentId":""}
]}`

// listBodies is what each list answers with, by list id.
var listBodies = map[string]string{
	rootList: `{"bookmarks":[
	  {"id":"bkroot","createdAt":"2026-08-01T10:00:00.000Z","title":"Straight in the root",
	   "content":{"type":"link","url":"https://example.com/root"}}
	]}`,
	workList: `{"bookmarks":[
	  {"id":"bkboth","createdAt":"2026-08-02T10:00:00.000Z","title":"In two lists",
	   "note":"the one worth keeping",
	   "tags":[{"id":"t1","name":"Homelab","attachedBy":"human"},
	           {"id":"t2","name":"DevOps","attachedBy":"ai"},
	           {"id":"t3","name":"Cloud Computing","attachedBy":"ai"}],
	   "content":{"type":"link","url":"https://www.example.com/both","title":"Crawled title",
	              "description":"What the crawler found","publisher":"Example"}},
	  {"id":"bkgone","createdAt":"2026-08-03T10:00:00.000Z","archived":true,"title":"Already read",
	   "content":{"type":"link","url":"https://example.com/read"}}
	]}`,
	deepList: `{"bookmarks":[
	  {"id":"bkboth","createdAt":"2026-08-02T10:00:00.000Z","title":"In two lists",
	   "content":{"type":"link","url":"https://www.example.com/both"}},
	  {"id":"bkdeep","createdAt":"2026-08-04T10:00:00.000Z",
	   "content":{"type":"link","url":"https://example.com/deep","title":"Only crawled"}}
	]}`,
	outsideList: `{"bookmarks":[
	  {"id":"bkaway","createdAt":"2026-08-05T10:00:00.000Z","title":"Not curated",
	   "content":{"type":"link","url":"https://example.com/away"}}
	]}`,
}

// call is one request the fake saw, so a test can assert what was actually sent
// rather than only what came back.
type call struct {
	method string
	path   string
	query  string
	body   map[string]any
}

type fake struct {
	server *httptest.Server
	calls  []call

	// listsBody overrides the list catalogue, for the ambiguous and missing
	// cases that are about the lists rather than about the bookmarks.
	listsBody string
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{listsBody: lists}

	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := call{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&seen.body)
		}
		f.calls = append(f.calls, seen)

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/lists":
			_, _ = w.Write([]byte(f.listsBody))

		case strings.HasSuffix(r.URL.Path, "/bookmarks") && strings.HasPrefix(r.URL.Path, "/api/v1/lists/"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/lists/"), "/bookmarks")
			body, ok := listBodies[id]
			if !ok {
				body = `{"bookmarks":[]}`
			}
			_, _ = w.Write([]byte(body))

		case r.URL.Path == "/api/v1/bookmarks/check-url":
			if r.URL.Query().Get("url") == "https://example.com/both" {
				_, _ = w.Write([]byte(`{"id":"bkboth","title":"In two lists"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)

		case strings.HasPrefix(r.URL.Path, "/api/v1/bookmarks/") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"id":"bkboth","title":"In two lists","note":"the one worth keeping",
			  "content":{"type":"link","url":"https://www.example.com/both"}}`))

		default:
			_, _ = w.Write([]byte(`{"id":"bknew"}`))
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fake) client() *karakeep.Client {
	return &karakeep.Client{
		BaseURL: f.server.URL, APIKey: "key", Namespace: "keep",
		CuratedList: "Dusk", HTTP: f.server.Client(),
	}
}

func refs(entities []string) map[string]bool {
	held := map[string]bool{}
	for _, ref := range entities {
		held[ref] = true
	}
	return held
}

// Only what somebody filed under the curated list reaches the catalog. This is
// the whole reason the plugin exists in this shape (ADR-0002).
func TestBatchObservesOnlyTheCuratedSubtree(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	var seen []string
	for _, entity := range batch.GetEntities() {
		seen = append(seen, entity.GetRef())
	}
	held := refs(seen)

	for _, want := range []string{
		"bookmark:keep/bkroot", "bookmark:keep/bkboth", "bookmark:keep/bkdeep",
		"bookmark-list:keep/l0root", "bookmark-list:keep/l1work", "bookmark-list:keep/l2deep",
	} {
		if !held[want] {
			t.Errorf("%s is missing, and it is inside the curated list", want)
		}
	}

	for _, unwanted := range []string{
		"bookmark:keep/bkaway", "bookmark-list:keep/l3away", "bookmark:keep/bkgone",
	} {
		if held[unwanted] {
			t.Errorf("%s reached the catalog, and it is outside the curated list or archived", unwanted)
		}
	}
}

// A bookmark filed in two lists is one thing in two places, not two things.
func TestBatchEmitsOneEntityPerBookmarkAndOneRelationPerFiling(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	count := 0
	for _, entity := range batch.GetEntities() {
		if entity.GetRef() == "bookmark:keep/bkboth" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("bkboth appears %d times, want once however many lists hold it", count)
	}

	var filings []string
	for _, relation := range batch.GetRelations() {
		if relation.GetFrom() == "bookmark:keep/bkboth" && relation.GetType() == karakeep.ListedIn {
			filings = append(filings, relation.GetTo())
		}
	}
	slices.Sort(filings)
	want := []string{"bookmark-list:keep/l1work", "bookmark-list:keep/l2deep"}
	if !slices.Equal(filings, want) {
		t.Errorf("filed in %v, want %v", filings, want)
	}
}

// A nested list hangs off its parent, and the root hangs off nothing, because
// its parent is outside the subtree and a relation to it would dangle.
func TestBatchNestsListsWithoutEscapingTheSubtree(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	nesting := map[string]string{}
	for _, relation := range batch.GetRelations() {
		if relation.GetType() == karakeep.NestedIn {
			nesting[relation.GetFrom()] = relation.GetTo()
		}
	}

	want := map[string]string{
		"bookmark-list:keep/l1work": "bookmark-list:keep/l0root",
		"bookmark-list:keep/l2deep": "bookmark-list:keep/l1work",
	}
	for from, to := range want {
		if nesting[from] != to {
			t.Errorf("%s nests in %q, want %q", from, nesting[from], to)
		}
	}
	if len(nesting) != len(want) {
		t.Errorf("nesting relations = %d, want %d: the root has no parent inside the subtree", len(nesting), len(want))
	}
}

// The split between what a person chose and what the tagger guessed is the
// signal this plugin curates on, so it has to survive into the catalog.
func TestBookmarkKeepsHumanAndMachineTagsApart(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	for _, entity := range batch.GetEntities() {
		if entity.GetRef() != "bookmark:keep/bkboth" {
			continue
		}
		attributes := entity.GetAttributes().AsMap()

		if got := attributes["tags"]; !slices.Equal(texts(got), []string{"Homelab"}) {
			t.Errorf("tags = %v, want only what a person attached", got)
		}
		if got := texts(attributes["auto_tags"]); !slices.Equal(got, []string{"Cloud Computing", "DevOps"}) {
			t.Errorf("auto_tags = %v, want what the tagger guessed", got)
		}
		return
	}
	t.Fatal("bkboth is not in the batch at all")
}

func texts(value any) []string {
	held, _ := value.([]any)
	out := make([]string, 0, len(held))
	for _, one := range held {
		text, _ := one.(string)
		out = append(out, text)
	}
	return out
}

// The url attribute is what Dusk renders as the visit link on an entity page,
// which for a bookmark is the only thing anybody came to the page for.
func TestBookmarkCarriesTheThingsAPageIsBuiltFrom(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	tests := []struct {
		ref   string
		title string
		url   string
	}{
		{"bookmark:keep/bkboth", "In two lists", "https://www.example.com/both"},

		// No title of its own, so the crawled one stands in.
		{"bookmark:keep/bkdeep", "Only crawled", "https://example.com/deep"},
	}

	found := map[string]map[string]any{}
	titles := map[string]string{}
	for _, entity := range batch.GetEntities() {
		found[entity.GetRef()] = entity.GetAttributes().AsMap()
		titles[entity.GetRef()] = entity.GetTitle()
	}

	for _, test := range tests {
		if titles[test.ref] != test.title {
			t.Errorf("%s title = %q, want %q", test.ref, titles[test.ref], test.title)
		}
		if found[test.ref]["url"] != test.url {
			t.Errorf("%s url = %v, want %q", test.ref, found[test.ref]["url"], test.url)
		}
	}

	if got := found["bookmark:keep/bkboth"]["domain"]; got != "example.com" {
		t.Errorf("domain = %v, want the host without www", got)
	}
	if got := found["bookmark:keep/bkboth"]["note"]; got != "the one worth keeping" {
		t.Errorf("note = %v, want the owner's own words carried across", got)
	}
}

// Dusk's search reads a name, a title and a description and never an attribute,
// so a bookmark nobody can find by its address is one nobody can find.
func TestBookmarkDescriptionCarriesTheURLIntoSearch(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	for _, entity := range batch.GetEntities() {
		if entity.GetRef() != "bookmark:keep/bkboth" {
			continue
		}
		for _, want := range []string{"https://www.example.com/both", "Runbooks", "Homelab"} {
			if !strings.Contains(entity.GetDescription(), want) {
				t.Errorf("the description does not mention %q, so search cannot find it by that", want)
			}
		}
		return
	}
	t.Fatal("bkboth is not in the batch at all")
}

// Archived bookmarks are what somebody has finished with, so they are observed
// only when asked for.
func TestIncludeArchivedIsAChoice(t *testing.T) {
	tests := []struct {
		name     string
		archived bool
		want     bool
	}{
		{name: "off by default", archived: false, want: false},
		{name: "on when asked", archived: true, want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newFake(t).client()
			client.IncludeArchived = test.archived

			batch, err := client.Batch(t.Context())
			if err != nil {
				t.Fatalf("Batch: %v", err)
			}

			seen := false
			for _, entity := range batch.GetEntities() {
				if entity.GetRef() == "bookmark:keep/bkgone" {
					seen = true
				}
			}
			if seen != test.want {
				t.Errorf("archived bookmark observed = %v, want %v", seen, test.want)
			}
		})
	}
}

// A renamed or mistyped curated list must fail rather than answer with nothing.
// An empty answer is a complete view, and Dusk would delete every bookmark it
// had (ADR-0002).
func TestAMissingCuratedListIsRefusedRatherThanAnsweredEmpty(t *testing.T) {
	tests := []struct {
		name  string
		lists string
		says  string
	}{
		{
			name:  "no list by that name",
			lists: `{"lists":[{"id":"a","name":"Reading","parentId":""}]}`,
			says:  "Reading",
		},
		{
			name:  "two lists by that name",
			lists: `{"lists":[{"id":"a","name":"Dusk","parentId":""},{"id":"b","name":"Dusk","parentId":"a"}]}`,
			says:  "2 lists",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFake(t)
			f.listsBody = test.lists

			batch, err := f.client().Batch(t.Context())
			if err == nil {
				t.Fatalf("answered with %d entities, want a refusal", len(batch.GetEntities()))
			}
			if !strings.Contains(err.Error(), test.says) {
				t.Errorf("the error is %q, and it has to name %q for anybody to fix it", err, test.says)
			}
		})
	}
}

// A ref built from Karakeep's own id reads back into that id, which is what
// lets an action find its subject in one request (ADR-0003).
func TestARefRoundTripsToTheKarakeepID(t *testing.T) {
	client := newFake(t).client()

	tests := []struct {
		name string
		kind string
		ref  string
		want string
		fine bool
	}{
		{name: "a bookmark", kind: karakeep.KindBookmark, ref: "bookmark:keep/bkboth", want: "bkboth", fine: true},
		{name: "a list", kind: karakeep.KindList, ref: "bookmark-list:keep/l1work", want: "l1work", fine: true},
		{name: "the wrong kind", kind: karakeep.KindBookmark, ref: "bookmark-list:keep/l1work"},
		{name: "another instance", kind: karakeep.KindBookmark, ref: "bookmark:elsewhere/bkboth"},
		{name: "not a ref at all", kind: karakeep.KindBookmark, ref: "bkboth"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := client.IDFrom(test.kind, test.ref)
			if test.fine {
				if err != nil {
					t.Fatalf("IDFrom: %v", err)
				}
				if got != test.want {
					t.Errorf("id = %q, want %q", got, test.want)
				}
				if built := client.Ref(test.kind, got); built != test.ref {
					t.Errorf("rebuilt ref = %q, want %q", built, test.ref)
				}
				return
			}
			if err == nil {
				t.Errorf("read %q out of %s, and it should have been refused", got, test.ref)
			}
		})
	}
}

// Whatever this plugin emits is what the catalog holds, so it is checked
// against the contract here rather than inside Dusk.
func TestBatchIsContractClean(t *testing.T) {
	batch, err := newFake(t).client().Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	encoded, err := protojson.Marshal(batch)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if result := conformance.ValidateBatch(encoded); !result.OK() {
		t.Fatalf("this plugin emits a batch Dusk would refuse:\n%s", result.Error())
	}
}

// Nothing here renders the crawled page body, so asking for it would be paying
// to throw megabytes away on every poll.
func TestReadingNeverAsksForPageContent(t *testing.T) {
	f := newFake(t)
	if _, err := f.client().Batch(t.Context()); err != nil {
		t.Fatalf("Batch: %v", err)
	}

	asked := 0
	for _, seen := range f.calls {
		if strings.Contains(seen.path, "/bookmarks") {
			asked++
			if !strings.Contains(seen.query, "includeContent=false") {
				t.Errorf("%s?%s does not turn page content off", seen.path, seen.query)
			}
		}
	}
	if asked == 0 {
		t.Fatal("no bookmark read happened at all")
	}
}
