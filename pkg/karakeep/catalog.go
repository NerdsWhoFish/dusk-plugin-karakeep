package karakeep

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/NerdsWhoFish/dusk-plugin-sdk/conformance"
	duskv1alpha1 "github.com/NerdsWhoFish/dusk-plugin-sdk/gen/dusk/v1alpha1"
)

// The kinds this plugin emits.
const (
	KindBookmark = "bookmark"
	KindList     = "bookmark-list"
)

// The relation types this plugin emits.
const (
	// ListedIn hangs a bookmark off the list somebody filed it in.
	ListedIn = "listed_in"

	// NestedIn hangs a list off the list it sits under.
	NestedIn = "nested_in"
)

// PluginID names this plugin to the host, and names it on every claim it makes.
// Dusk restamps provenance with its own scope, so setting it is what makes a
// batch valid on its own rather than only once the host has touched it.
const PluginID = "karakeep"

// Batch turns the curated subtree into entities and relations. The lists are
// what make it a graph rather than a dump of every URL somebody ever saved,
// because a list is what they decided the link was for (ADR-0002).
func (c *Client) Batch(ctx context.Context) (*duskv1alpha1.IngestBatch, error) {
	curated, err := c.Curated(ctx)
	if err != nil {
		return nil, err
	}

	batch := &duskv1alpha1.IngestBatch{SchemaVersion: conformance.SchemaVersion}
	for _, list := range curated.Lists {
		batch.Entities = append(batch.Entities, c.listEntity(list, curated.Counts[list.ID]))
		if curated.InSubtree(list.ParentID) {
			batch.Relations = append(batch.Relations, c.relation(
				c.Ref(KindList, list.ID), c.Ref(KindList, list.ParentID), NestedIn))
		}
	}

	for _, bookmark := range curated.Bookmarks {
		batch.Entities = append(batch.Entities, c.bookmarkEntity(bookmark, curated.Filed[bookmark.ID]))
		for _, list := range curated.Filed[bookmark.ID] {
			batch.Relations = append(batch.Relations, c.relation(
				c.Ref(KindBookmark, bookmark.ID), c.Ref(KindList, list.ID), ListedIn))
		}
	}

	sortBatch(batch)
	return batch, nil
}

// Collection is the curated subtree: the lists reachable from the root, the
// bookmarks filed anywhere in it, and which list each one came from.
type Collection struct {
	// Root is the list the operator named. It is part of Lists.
	Root List

	Lists     []List
	Bookmarks []Bookmark

	// Filed maps a bookmark id to every curated list holding it. A bookmark in
	// two lists is one entity with two relations, not two entities.
	Filed map[string][]List

	// Counts is how many bookmarks each list holds directly.
	Counts map[string]int

	subtree map[string]bool
}

// InSubtree reports whether a list id is part of the curated subtree.
func (c Collection) InSubtree(id string) bool { return c.subtree[id] }

// Curated walks the subtree under the configured list. A missing root is
// refused rather than answered with nothing, because an empty answer would
// tell Dusk every bookmark had been deleted (ADR-0002).
func (c *Client) Curated(ctx context.Context) (*Collection, error) {
	lists, err := c.Lists(ctx)
	if err != nil {
		return nil, err
	}

	root, err := findList(lists, c.curatedList())
	if err != nil {
		return nil, err
	}

	collection := &Collection{
		Root:    *root,
		Filed:   map[string][]List{},
		Counts:  map[string]int{},
		subtree: map[string]bool{root.ID: true},
	}

	// Breadth first from the root, so a list is only ever visited after its
	// parent and the relation it needs already has something to point at.
	for frontier := []List{*root}; len(frontier) > 0; {
		list := frontier[0]
		frontier = frontier[1:]
		collection.Lists = append(collection.Lists, list)

		for _, candidate := range lists {
			if candidate.ParentID == list.ID && !collection.subtree[candidate.ID] {
				collection.subtree[candidate.ID] = true
				frontier = append(frontier, candidate)
			}
		}
	}

	seen := map[string]bool{}
	for _, list := range collection.Lists {
		bookmarks, err := c.BookmarksInList(ctx, list.ID)
		if err != nil {
			return nil, err
		}

		for _, bookmark := range bookmarks {
			if !c.observable(bookmark) {
				continue
			}
			collection.Counts[list.ID]++
			collection.Filed[bookmark.ID] = append(collection.Filed[bookmark.ID], list)

			if !seen[bookmark.ID] {
				seen[bookmark.ID] = true
				collection.Bookmarks = append(collection.Bookmarks, bookmark)
			}
		}
	}
	return collection, nil
}

// observable decides whether a bookmark reaches the catalog at all. An id that
// cannot survive a ref is dropped rather than mangled, because a mangled one
// would no longer read back as the id every action resolves through (ADR-0003).
func (c *Client) observable(bookmark Bookmark) bool {
	if bookmark.ID == "" || strings.ContainsAny(bookmark.ID, "/:") {
		return false
	}
	return c.IncludeArchived || !bookmark.Archived
}

// findList resolves the curated root by name. Two lists sharing it is refused
// rather than guessed: picking one would silently decide which half of somebody
// else's collection the catalog holds.
func findList(lists []List, name string) (*List, error) {
	var matches []List
	for _, list := range lists {
		if strings.EqualFold(list.Name, name) {
			matches = append(matches, list)
		}
	}

	switch len(matches) {
	case 1:
		return &matches[0], nil
	case 0:
		return nil, fmt.Errorf("karakeep: no list is named %q, so there is nothing curated to observe. There is %s",
			name, named(lists))
	default:
		return nil, fmt.Errorf("karakeep: %d lists are named %q and picking one would decide which half of the collection the catalog holds", len(matches), name)
	}
}

func named(lists []List) string {
	if len(lists) == 0 {
		return "no list on the instance at all"
	}

	names := make([]string, 0, len(lists))
	for _, list := range lists {
		names = append(names, list.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// Ref is the catalog identity of a Karakeep thing. The name half is Karakeep's
// own id, so a ref reads back into the id an action needs (ADR-0003).
func (c *Client) Ref(kind, id string) string {
	return conformance.CanonicalRef(kind, c.namespace(), id)
}

// IDFrom reads the Karakeep id back out of a ref, refusing one of the wrong
// kind so an action cannot be pointed at a list and told it is a bookmark.
func (c *Client) IDFrom(kind, ref string) (string, error) {
	gotKind, gotNamespace, name, err := conformance.ParseRef(ref)
	if err != nil {
		return "", fmt.Errorf("karakeep: %w", err)
	}
	if gotKind != kind {
		return "", fmt.Errorf("karakeep: %s names a %s, and this needs a %s", ref, gotKind, kind)
	}
	if gotNamespace != c.namespace() {
		return "", fmt.Errorf("karakeep: %s is in namespace %s, and this instance is %s", ref, gotNamespace, c.namespace())
	}
	return name, nil
}

func (c *Client) bookmarkEntity(bookmark Bookmark, lists []List) *duskv1alpha1.Entity {
	fields := map[string]any{
		"type":      bookmark.Content.Type,
		"archived":  bookmark.Archived,
		"favourite": bookmark.Favourited,
	}

	// A url attribute is what Dusk turns into the visit link at the top of an
	// entity page, which for a bookmark is the entire point of the page.
	put := func(name, value string) {
		if value != "" {
			fields[name] = value
		}
	}
	put("url", bookmark.Content.URL)
	put("domain", hostOf(bookmark.Content.URL))
	put("saved", bookmark.CreatedAt)
	put("author", bookmark.Content.Author)
	put("publisher", bookmark.Content.Publisher)
	put("summary", bookmark.Summary)
	put("karakeep_url", c.deepLink("/dashboard/preview/"+bookmark.ID))

	// The owner's own words about the bookmark. This is the one part of a
	// bookmark that is genuinely a note, and it rides as an attribute because
	// Dusk's plugin path has nowhere to put a note (ADR-0001).
	put("note", bookmark.Note)

	putAll(fields, "tags", bookmark.HumanTags())
	putAll(fields, "auto_tags", bookmark.AutoTags())
	putAll(fields, "lists", listNames(lists))

	attributes, _ := structpb.NewStruct(fields)
	return &duskv1alpha1.Entity{
		Ref:         c.Ref(KindBookmark, bookmark.ID),
		Kind:        KindBookmark,
		Namespace:   c.namespace(),
		Name:        bookmark.ID,
		Title:       bookmark.Name(),
		Description: describeBookmark(bookmark, lists),
		Attributes:  attributes,
		Provenance:  &duskv1alpha1.Provenance{Source: PluginID},
	}
}

func (c *Client) listEntity(list List, held int) *duskv1alpha1.Entity {
	fields := map[string]any{"bookmarks": held}
	if list.Icon != "" {
		fields["icon"] = list.Icon
	}
	if link := c.deepLink("/dashboard/lists/" + list.ID); link != "" {
		fields["url"] = link
	}
	attributes, _ := structpb.NewStruct(fields)

	return &duskv1alpha1.Entity{
		Ref:         c.Ref(KindList, list.ID),
		Kind:        KindList,
		Namespace:   c.namespace(),
		Name:        list.ID,
		Title:       list.Name,
		Description: describeList(list, held),
		Attributes:  attributes,
		Provenance:  &duskv1alpha1.Provenance{Source: PluginID},
	}
}

func (c *Client) relation(from, to, kind string) *duskv1alpha1.Relation {
	return &duskv1alpha1.Relation{
		From: from, To: to, Type: kind,
		Provenance: &duskv1alpha1.Provenance{Source: PluginID},
	}
}

// describeBookmark carries the URL and the lists into prose, because Dusk's
// search reads a name, a title and a description and never an attribute.
func describeBookmark(bookmark Bookmark, lists []List) string {
	said := bookmark.Content.Description
	if said != "" && !strings.HasSuffix(said, ".") {
		said += "."
	}
	if said != "" {
		said += "\n\n"
	}

	if bookmark.Content.URL != "" {
		said += bookmark.Content.URL + ". "
	}
	if names := listNames(lists); len(names) > 0 {
		said += "Filed under " + strings.Join(names, " and ") + ". "
	}
	if tags := bookmark.HumanTags(); len(tags) > 0 {
		said += "Tagged " + strings.Join(tags, ", ") + ". "
	}
	return said + "Bookmarked in Karakeep, observed by Dusk."
}

func describeList(list List, held int) string {
	said := list.Name + " holds " + fmt.Sprintf("%d", held)
	if held == 1 {
		said += " bookmark"
	} else {
		said += " bookmarks"
	}
	if list.Description != "" {
		said += ". " + strings.TrimSuffix(list.Description, ".")
	}
	return said + ". A curated Karakeep list, observed by Dusk."
}

func listNames(lists []List) []string {
	names := make([]string, 0, len(lists))
	for _, list := range lists {
		names = append(names, list.Name)
	}
	sort.Strings(names)
	return names
}

func putAll(fields map[string]any, name string, values []string) {
	if len(values) == 0 {
		return
	}
	sort.Strings(values)

	held := make([]any, 0, len(values))
	for _, value := range values {
		held = append(held, value)
	}
	fields[name] = held
}

// deepLink points at the Karakeep page for a thing, so an operator reading the
// catalog can get to where they would change it.
func (c *Client) deepLink(path string) string {
	if c.BaseURL == "" {
		return ""
	}
	return strings.TrimSuffix(c.BaseURL, "/") + path
}

// sortBatch keeps a batch stable, so a diff between runs shows what changed
// rather than what happened to be iterated first.
func sortBatch(batch *duskv1alpha1.IngestBatch) {
	sort.Slice(batch.Entities, func(i, j int) bool {
		return batch.Entities[i].GetRef() < batch.Entities[j].GetRef()
	})
	sort.Slice(batch.Relations, func(i, j int) bool {
		left, right := batch.Relations[i], batch.Relations[j]
		if left.GetFrom() != right.GetFrom() {
			return left.GetFrom() < right.GetFrom()
		}
		return left.GetTo() < right.GetTo()
	})
}
