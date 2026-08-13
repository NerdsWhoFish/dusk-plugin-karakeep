package serve_test

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/NerdsWhoFish/dusk-plugin-sdk/conformance"
	duskv1alpha1 "github.com/NerdsWhoFish/dusk-plugin-sdk/gen/dusk/v1alpha1"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/internal/serve"
)

// TestLive runs the real RPCs against a real instance over a real socket.
// Read only: it calls nothing that writes.
func TestLive(t *testing.T) {
	base, key := os.Getenv("KARAKEEP_URL"), os.Getenv("KARAKEEP_API_KEY")
	if base == "" || key == "" {
		t.Skip("set KARAKEEP_URL and KARAKEEP_API_KEY to read a real instance")
	}

	settings := map[string]any{"base_url": base, "api_key": key}
	for field, name := range map[string]string{
		"curated_list": "KARAKEEP_CURATED_LIST",
		"namespace":    "KARAKEEP_NAMESPACE",
	} {
		if value := os.Getenv(name); value != "" {
			settings[field] = value
		}
	}
	config, err := structpb.NewStruct(settings)
	if err != nil {
		t.Fatalf("config: %v", err)
	}

	client := live(t)

	valid, err := client.ValidateConfig(t.Context(), &duskv1alpha1.ValidateConfigRequest{Config: config})
	if err != nil {
		t.Fatalf("ValidateConfig: %v", err)
	}
	if !valid.GetOk() {
		t.Fatalf("the instance refused this configuration: %s", valid.GetMessage())
	}
	t.Log("ValidateConfig: " + valid.GetMessage())

	stream, err := client.Ingest(t.Context(), &duskv1alpha1.IngestRequest{Config: config})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	response, err := stream.Recv()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	batch := response.GetBatch()

	kinds := map[string]int{}
	for _, entity := range batch.GetEntities() {
		kinds[entity.GetKind()]++
	}
	t.Logf("Ingest returned %v and %d relations", kinds, len(batch.GetRelations()))

	if len(batch.GetEntities()) == 0 {
		t.Fatal("the instance answered with no entities at all")
	}

	encoded, err := protojson.Marshal(batch)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if result := conformance.ValidateBatch(encoded); !result.OK() {
		t.Fatalf("a real instance produced a batch Dusk would refuse:\n%s", result.Error())
	}

	for _, entity := range batch.GetEntities() {
		t.Logf("%s %q %v", entity.GetRef(), entity.GetTitle(), entity.GetAttributes().AsMap())
	}
}

// live serves the plugin with no injected Connect, so the client it builds from
// the configuration is the one it would build inside Dusk.
func live(t *testing.T) duskv1alpha1.PluginServiceClient {
	t.Helper()

	dir, err := os.MkdirTemp("/tmp", "dpk")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := grpc.NewServer()
	duskv1alpha1.RegisterPluginServiceServer(server, &serve.Server{Version: "live"})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return duskv1alpha1.NewPluginServiceClient(conn)
}
