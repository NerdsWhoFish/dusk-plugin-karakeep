package karakeep_test

import (
	"os"
	"testing"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/pkg/karakeep"
)

// TestLive reads a real instance. Read only, permanently: a test run must
// never be able to change somebody's bookmarks, so the write paths are covered
// against a fake where a mistake costs nothing.
func TestLive(t *testing.T) {
	base, key := os.Getenv("KARAKEEP_URL"), os.Getenv("KARAKEEP_API_KEY")
	if base == "" || key == "" {
		t.Skip("set KARAKEEP_URL and KARAKEEP_API_KEY to read a real instance")
	}

	client := &karakeep.Client{
		BaseURL:     base,
		APIKey:      key,
		Namespace:   os.Getenv("KARAKEEP_NAMESPACE"),
		CuratedList: os.Getenv("KARAKEEP_CURATED_LIST"),
	}

	lists, err := client.Lists(t.Context())
	if err != nil {
		t.Fatalf("Lists: %v", err)
	}
	t.Logf("the instance has %d lists", len(lists))

	curated, err := client.Curated(t.Context())
	if err != nil {
		t.Fatalf("Curated: %v", err)
	}
	t.Logf("%q holds %d bookmarks across %d lists",
		curated.Root.Name, len(curated.Bookmarks), len(curated.Lists))

	batch, err := client.Batch(t.Context())
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}

	kinds := map[string]int{}
	for _, entity := range batch.GetEntities() {
		kinds[entity.GetKind()]++
	}
	t.Logf("batch: %v, %d relations", kinds, len(batch.GetRelations()))

	if len(batch.GetEntities()) == 0 {
		t.Error("the curated list exists and holds nothing, which is a catalog with no bookmarks in it")
	}

	// A real collection is the only place the curation ratio can be measured,
	// and it is the number ADR-0002 turns on.
	human, machine := 0, 0
	for _, bookmark := range curated.Bookmarks {
		human += len(bookmark.HumanTags())
		machine += len(bookmark.AutoTags())
	}
	t.Logf("tags on curated bookmarks: %d attached by a person, %d by the tagger", human, machine)
}
