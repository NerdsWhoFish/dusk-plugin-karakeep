# 2. Only the curated subtree is observed

Date: 2026-08-13

## Status

Accepted

## Context and Problem Statement

A bookmark collection is large and almost entirely low signal.
Karakeep exists to make saving a link frictionless, so people save thousands of them, and the great majority are read once and never thought about again.

A catalog is the opposite kind of thing.
[ADR-0027](https://github.com/NerdsWhoFish/dusk/blob/main/adr/0027-design-target.md) targets a single operator, whose whole catalog is perhaps a few hundred entities.
A plugin that emitted every bookmark would be the largest source in the catalog by an order of magnitude, and search would return links where somebody was looking for a service.

This is not hypothetical: it is the same failure the OCI plugin faces, and one source already dominating an install is why it is worth deciding rather than discovering.

So: which bookmarks deserve an entity?

## Considered Options

1. **Everything**, and let search ranking sort it out.
2. **Tagged items only**, since a tag is a statement that a bookmark is about something.
3. **Recent items only**, on a rolling window.
4. **Favourites only**, using Karakeep's own star.
5. **A named list and everything under it**, so the operator says which bookmarks are catalog-worthy by filing them.

## Decision Outcome

Chosen: **option 5**.

A `curated_list` configuration field names one list.
That list, every list nested under it at any depth, and every bookmark filed in any of them is what the catalog holds.
Everything else stays in Karakeep and is never read.

**Lists are the only human signal in a Karakeep collection.**
This was measured against a real instance rather than assumed, and the numbers are stark.
On an instance with 45 bookmarks there were **141 distinct tags**, and of 179 tag attachments **149 were `attachedBy: "ai"`** against 30 by a person, averaging four tags per bookmark.
Karakeep's tagger runs on every bookmark automatically, so tags are a machine's guess about a page rather than a person's decision about a link.
Filing a bookmark in a list is a deliberate act that nothing does on the owner's behalf.

The subtree, rather than one flat list, is because a curated collection wants sections.
It also makes the lists worth emitting as entities: `bookmark-list` becomes the thing a bookmark hangs off, and the catalog gets a graph instead of a pile.

**Human tags are still kept, as attributes.**
A tag a person attached is signal, and the 30 in that sample are worth having.
They ride as a `tags` attribute, with the machine's guesses separated into `auto_tags`, and **no tag ever becomes an entity**.
141 tag entities for 45 bookmarks is the flooding problem in its purest form.

**Archived bookmarks are excluded by default**, behind an `include_archived` switch.
An archive is where a bookmark goes to stop being interesting.

### A missing curated list is an error, not an empty answer

If the named list is not there, `Ingest` fails and names the lists that do exist.

This looks like the wrong call, because "the list is empty" and "the list is missing" both plausibly mean "no bookmarks".
It is not, and the reason is [ADR-0011](https://github.com/NerdsWhoFish/dusk/blob/main/adr/0011-ingester-scheduling.md): an observation is complete by contract, so a successful empty batch tells Dusk that every bookmark it knew about has been deleted.
Renaming a list in the Karakeep UI, or mistyping it in the configuration form, would silently empty that half of the catalog.
A rename is far likelier than somebody actually emptying their collection, so the ambiguous case resolves to the failure that keeps data.

An empty list that genuinely exists still returns an empty batch, because that is a real answer.

Two lists sharing the name are refused rather than picked between, which is the same rule the Kubernetes plugin applies when two workloads match a service.

### The default is `Dusk`

Not `Catalog`, `Starred` or `Bookmarks`.
A list named after the thing reading it is self-explanatory when somebody finds it in their sidebar six months later, and it will not collide with a convention they already run for something else.

## Consequences

### Good

- The catalog holds bookmarks somebody chose, so a search result is worth the row it takes.
- Curation is one gesture in the UI the operator already uses, and it is reversible with another. Nothing has to be configured in Dusk to add a bookmark to the catalog.
- The read is cheap and scales with the curated set rather than the collection: one request for the lists, one paginated request per curated list, and `includeContent=false` throughout so the crawled page body is never fetched.
- Sections come for free, because the subtree is already how people organise a list.
- Two actions, `file_bookmark` and `unfile_bookmark`, become genuinely meaningful: they are how something enters and leaves the catalog, and neither destroys anything.

### Bad

- **Nothing at all is observed until the operator makes a list.** A freshly installed plugin fails validation with "no list is named Dusk", which reads like a broken plugin rather than an unfinished setup. The message names the lists that do exist, which is the best mitigation available and is not the same as it being obvious.
- Curation is manual and will rot. Bookmarks filed once and never revisited stay in the catalog forever, and the plugin has no opinion about age.
- A bookmark filed in two curated lists is one entity with two relations, which is correct, but its `lists` attribute makes it look duplicated in a table view.
- The curated root list is itself emitted as a `bookmark-list` entity even when it holds nothing directly, which is how nesting stays a single rule with no special case, and which looks like an empty stub on the entity list.
- Excluding archived items by default means "everything I have read" is invisible unless somebody finds the switch, and reading history is arguably the more interesting half of a bookmark collection.

### Rejected because

- **Option 1** is the failure this ADR exists to prevent. Search ranking cannot fix a corpus where 95% of the rows are noise, because relevance is judged within what was emitted.
- **Option 2** was rejected on measurement, not on taste. It sounds like the most natural signal and it is the worst one available here: on a real instance 83% of tag attachments came from the AI tagger, so "tagged items only" is very nearly "everything", with the added cruelty that it looks curated.
- **Option 3** answers a question nobody asked. Recency is what Karakeep's own default view already gives, and a rolling window makes the catalog change under the operator with nothing having happened, which is precisely the kind of movement a catalog should not have.
- **Option 4** is close to right and was the runner up. Favourites are unambiguously human. It was rejected because a single flat flag cannot express sections, so the catalog would get bookmarks with nothing to hang them off, and because a star already means something to most people that is not "put this in my service catalog". A list can be created for this purpose; the star cannot be re-purposed without taking it away from what it was already used for.
