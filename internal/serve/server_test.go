package serve_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/NerdsWhoFish/dusk-plugin-sdk/conformance"
	duskv1alpha1 "github.com/NerdsWhoFish/dusk-plugin-sdk/gen/dusk/v1alpha1"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/internal/serve"
	"github.com/NerdsWhoFish/dusk-plugin-karakeep/pkg/karakeep"
)

// Shaped the way Karakeep answers: lists nest through parentId, and the curated
// root is the only way into the subtree.
const lists = `{"lists":[
  {"id":"root","name":"Dusk","parentId":""},
  {"id":"work","name":"Work","parentId":"root"},
  {"id":"away","name":"Everything else","parentId":""}
]}`

const curated = `{"bookmarks":[
  {"id":"bkone","createdAt":"2026-08-02T10:00:00.000Z","title":"Something worth keeping",
   "content":{"type":"link","url":"https://example.com/one"}}
]}`

const uncurated = `{"bookmarks":[
  {"id":"bkaway","createdAt":"2026-08-05T10:00:00.000Z","title":"Everything else",
   "content":{"type":"link","url":"https://example.com/away"}}
]}`

func dial(t *testing.T) duskv1alpha1.PluginServiceClient {
	t.Helper()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/lists":
			_, _ = io.WriteString(w, lists)
		case r.URL.Path == "/api/v1/lists/work/bookmarks":
			_, _ = io.WriteString(w, curated)
		case r.URL.Path == "/api/v1/lists/away/bookmarks":
			_, _ = io.WriteString(w, uncurated)
		case strings.HasPrefix(r.URL.Path, "/api/v1/bookmarks/"):
			_, _ = io.WriteString(w, `{"id":"bkone","title":"Something worth keeping",
			  "content":{"type":"link","url":"https://example.com/one"}}`)
		default:
			_, _ = io.WriteString(w, `{"bookmarks":[]}`)
		}
	}))
	t.Cleanup(upstream.Close)

	// Not t.TempDir: on macOS its path alone is most of the ~104 byte limit a
	// unix socket address has.
	dir, err := os.MkdirTemp("/tmp", "dpk")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	listener, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := grpc.NewServer()
	duskv1alpha1.RegisterPluginServiceServer(server, &serve.Server{
		Version: "test",
		Connect: func(settings serve.Settings) *karakeep.Client {
			return &karakeep.Client{
				BaseURL: upstream.URL, APIKey: settings.APIKey,
				Namespace: settings.Namespace, CuratedList: settings.CuratedList,
				IncludeArchived: settings.IncludeArchived, HTTP: upstream.Client(),
			}
		},
	})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("unix://"+filepath.Join(dir, "s"),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return duskv1alpha1.NewPluginServiceClient(conn)
}

func config(t *testing.T) *structpb.Struct {
	t.Helper()
	built, err := structpb.NewStruct(map[string]any{
		"base_url": "https://karakeep.example.com", "api_key": "key",
		"namespace": "keep", "curated_list": "Dusk",
	})
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	return built
}

func describe(t *testing.T) *duskv1alpha1.DescribeResponse {
	t.Helper()
	described, err := dial(t).Describe(t.Context(), &duskv1alpha1.DescribeRequest{})
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	return described
}

// Everything downstream is built from Describe, so a plugin that describes
// itself wrongly fails later, in Dusk, with an error naming Dusk.
func TestDescribeIsConformant(t *testing.T) {
	if result := conformance.ValidateDescribe(describe(t)); !result.OK() {
		t.Fatalf("this plugin describes itself wrongly:\n%s", result.Error())
	}
}

// The class is what decides whether a human is asked, so getting it wrong is
// the most damaging mistake available here. Deleting leaves Karakeep; every
// other action is a flag, a tag or a filing, and all of them are reversible.
func TestActionClassesMatchWhatTheyActuallyDo(t *testing.T) {
	classes := map[string]duskv1alpha1.ActionClass{}
	proof := map[string]string{}
	for _, action := range describe(t).GetActions() {
		classes[action.GetName()] = action.GetClass()
		proof[action.GetName()] = action.GetProofFrom()
	}

	want := map[string]duskv1alpha1.ActionClass{
		serve.ActionSave:     duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
		serve.ActionArchive:  duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
		serve.ActionTag:      duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
		serve.ActionAnnotate: duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
		serve.ActionFile:     duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
		serve.ActionUnfile:   duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
		serve.ActionDelete:   duskv1alpha1.ActionClass_ACTION_CLASS_DESTRUCTIVE,
	}

	for name, class := range want {
		if classes[name] != class {
			t.Errorf("%s is %s, want %s", name, classes[name], class)
		}
		if proof[name] == "" {
			t.Errorf("%s changes something and names no read to prove it was read first", name)
		}
	}
	if len(classes) != len(want) {
		t.Errorf("declared %d actions, want %d: an undeclared one is unreachable and an extra one is unaccounted for", len(classes), len(want))
	}
}

// Every view here is declared rather than drawn, so this plugin ships no
// JavaScript and Dusk has no decision to make about trusting any.
func TestEveryViewIsDeclaredAndShipsNoJavaScript(t *testing.T) {
	views := describe(t).GetUi()
	if len(views) == 0 {
		t.Fatal("declared no views at all")
	}

	for _, view := range views {
		if view.GetSpec() == nil {
			t.Errorf("%q has no spec, so it is drawn and this plugin publishes no assets", view.GetTitle())
		}
		if view.GetElement() != "" || view.GetAsset() != "" {
			t.Errorf("%q names an element or asset, and GetAsset serves nothing", view.GetTitle())
		}
	}
}

// A plugin that declares no assets must not pretend to serve one.
func TestGetAssetServesNothing(t *testing.T) {
	stream, err := dial(t).GetAsset(t.Context(), &duskv1alpha1.GetAssetRequest{Name: "anything.js"})
	if err != nil {
		t.Fatalf("GetAsset: %v", err)
	}
	if _, err := stream.Recv(); err == nil {
		t.Error("served an asset it never declared")
	}
}

// The curated list is the whole contract with the operator: what is in it is in
// the catalog, and what is not is not (ADR-0002).
func TestIngestReturnsOnlyTheCuratedSubtree(t *testing.T) {
	stream, err := dial(t).Ingest(t.Context(), &duskv1alpha1.IngestRequest{Config: config(t)})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	response, err := stream.Recv()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	batch := response.GetBatch()

	kinds := map[string]int{}
	held := map[string]bool{}
	for _, entity := range batch.GetEntities() {
		kinds[entity.GetKind()]++
		held[entity.GetRef()] = true
	}

	if kinds[karakeep.KindBookmark] != 1 {
		t.Errorf("bookmarks = %d, want only the one filed under the curated list", kinds[karakeep.KindBookmark])
	}
	if kinds[karakeep.KindList] != 2 {
		t.Errorf("lists = %d, want the root and its one child", kinds[karakeep.KindList])
	}
	if held["bookmark:keep/bkaway"] {
		t.Error("a bookmark outside the curated list reached the catalog")
	}
	if batch.GetPartial() {
		t.Error("a successful batch claimed to be partial")
	}
}

// A bad credential or a renamed list has to fail where it was entered, not as
// an ingest hours later that quietly observes nothing.
func TestValidateConfigRefusesWhatCannotWork(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		blames  string
		accepts bool
	}{
		{
			name:   "no key",
			config: map[string]any{"base_url": "https://karakeep.example.com"},
			blames: "api_key",
		},
		{
			name:   "no url",
			config: map[string]any{"api_key": "key"},
			blames: "base_url",
		},
		{
			name:   "a list that is not there",
			config: map[string]any{"base_url": "https://karakeep.example.com", "api_key": "key", "curated_list": "Reading"},
			blames: "curated_list",
		},
		{
			name:    "everything named",
			config:  map[string]any{"base_url": "https://karakeep.example.com", "api_key": "key", "curated_list": "Dusk"},
			accepts: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			built, err := structpb.NewStruct(test.config)
			if err != nil {
				t.Fatalf("config: %v", err)
			}

			got, err := dial(t).ValidateConfig(t.Context(), &duskv1alpha1.ValidateConfigRequest{Config: built})
			if err != nil {
				t.Fatalf("ValidateConfig: %v", err)
			}
			if got.GetOk() != test.accepts {
				t.Fatalf("accepted = %v, want %v (%s)", got.GetOk(), test.accepts, got.GetMessage())
			}
			if test.accepts {
				return
			}
			if _, ok := got.GetFieldErrors()[test.blames]; !ok {
				t.Errorf("field errors = %v, want the failure attributed to %s", got.GetFieldErrors(), test.blames)
			}
		})
	}
}

// Whoever is approving a delete wants to know which bookmark, and a preview
// that repeats the ref back tells them nothing they did not already have.
func TestDryRunNamesTheBookmarkRatherThanTheRef(t *testing.T) {
	tests := []struct {
		name   string
		action string
		params map[string]any
		says   string
	}{
		{name: "deleting", action: serve.ActionDelete, says: "Something worth keeping"},
		{name: "archiving", action: serve.ActionArchive, says: "archive"},
		{
			name: "bringing one back", action: serve.ActionArchive,
			params: map[string]any{"archived": false}, says: "back out of the archive",
		},
		{
			name: "tagging", action: serve.ActionTag,
			params: map[string]any{"tags": "Homelab, Reading"}, says: "Homelab, Reading",
		},
		{
			name: "unfiling", action: serve.ActionUnfile,
			params: map[string]any{"list": "Work"}, says: "leaving it in Karakeep",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params, err := structpb.NewStruct(test.params)
			if err != nil {
				t.Fatalf("params: %v", err)
			}

			got, err := dial(t).DryRun(t.Context(), &duskv1alpha1.DryRunRequest{
				Ref: "bookmark:keep/bkone", Action: test.action, Params: params, Config: config(t),
			})
			if err != nil {
				t.Fatalf("DryRun: %v", err)
			}
			if !got.GetSupported() {
				t.Fatalf("%s cannot be previewed, and every action here can", test.action)
			}
			if !strings.Contains(got.GetSummary(), test.says) {
				t.Errorf("the preview says %q, and it has to mention %q", got.GetSummary(), test.says)
			}
		})
	}
}

// An action pointed at the wrong kind of thing must refuse rather than send a
// list id where a bookmark id belongs.
func TestInvokeRefusesARefOfTheWrongKind(t *testing.T) {
	got, err := dial(t).Invoke(t.Context(), &duskv1alpha1.InvokeRequest{
		Ref: "bookmark-list:keep/work", Action: serve.ActionArchive, Config: config(t),
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got.GetOk() {
		t.Fatal("archived something that is not a bookmark")
	}
}
