# dusk-plugin-karakeep

Observes a curated slice of your [Karakeep](https://karakeep.app) bookmarks, and acts on them, for [Dusk](https://github.com/NerdsWhoFish/dusk).

## It observes what you curated, not what you saved

Karakeep exists to make saving a link frictionless, so a collection is thousands of links, most of which were read once.
A catalog is a few hundred things you care about.
Emitting every bookmark would make this the largest source in the catalog by an order of magnitude and turn search into a link dump.

So it emits nothing until you say what matters: **make a list called `Dusk`, and file the bookmarks worth cataloguing into lists under it.**
That list, everything nested under it at any depth, and every bookmark filed in any of them is what Dusk holds.
Nothing else is ever read.

Filing a bookmark in a list is a deliberate act.
Tagging is not: Karakeep's AI tagger runs on everything automatically, and on a real instance **149 of 179 tag attachments came from the tagger** rather than a person, with 141 distinct tags across 45 bookmarks.
That is why lists are the signal and tags are not, and why no tag ever becomes an entity.
[ADR-0002](adr/0002-only-the-curated-subtree-is-observed.md) has the full argument, including the four curation schemes that were rejected.

**A curated list that is not there is an error, not an empty answer.**
An observation is complete by contract, so answering with nothing tells Dusk every bookmark was deleted.
Renaming the list in Karakeep, or mistyping it in the form, would otherwise empty that half of the catalog silently.
A list that exists and is empty still returns empty, because that is a real answer.

## What it emits

- **`bookmark`** per curated bookmark.
  Its `url` attribute is what Dusk renders as the visit link at the top of the page, which for a bookmark is the whole point of the page.
  Tags a person attached are `tags`; what the tagger guessed is kept separately as `auto_tags`.
  The URL and the lists it is filed under are also written into the description, because Dusk's search reads a title and a description and never an attribute.
- **`bookmark-list`** per list in the curated subtree, including the root.
- **`listed_in`** from a bookmark to each list holding it. A bookmark in two lists is one entity with two relations, not two entities.
- **`nested_in`** from a list to its parent, so sections keep their shape.

Archived bookmarks are excluded unless you ask for them.
An archive is where a bookmark goes to stop being interesting.

## Actions

| Action | Class | What it does |
| --- | --- | --- |
| `save_bookmark` | Mutating | Save a URL. Optionally file it in a list, because a bookmark in no curated list is saved but invisible to the catalog |
| `archive_bookmark` | Mutating | Mark it read, or bring it back. Karakeep keeps everything about an archived bookmark |
| `tag_bookmark` | Mutating | Attach tags, as a person rather than as the tagger |
| `annotate_bookmark` | Mutating | Replace the note kept with it |
| `file_bookmark` | Mutating | Put it in a list. Filing it in a curated list is how it enters the catalog |
| `unfile_bookmark` | Mutating | Take it out of a list. **The bookmark survives**; taking it out of its last curated list removes the entity, which looks like a deletion and is not |
| `delete_bookmark` | **Destructive** | Gone from Karakeep, with its tags, highlights and archived copy |

Only deleting is destructive, and it is the only one that needs confirmation.
Everything else is a flag, a tag or a filing, all of which are undone by doing the opposite.
Marking `unfile_bookmark` destructive was tempting because the entity does vanish, but a class describes what happens to the system rather than to the catalog, and asking for confirmation on a reversible filing is how confirmation stops meaning anything.

Every action names the read that yields its proof token, and every one supports a dry run that names the bookmark rather than repeating the ref back at you.

**A ref carries Karakeep's own id**, so an action finds its subject in one request rather than walking the collection.
The cost is a ref nobody can read, which is argued out in [ADR-0003](adr/0003-a-ref-carries-the-karakeep-id.md).

## A view with no JavaScript

A bookmark page and a list page each get a **declared** view: a layout and a list of fields that Dusk renders with its own React ([ADR-0020](https://github.com/NerdsWhoFish/dusk/blob/main/adr/0020-plugin-ui.md)'s first tier).
This plugin ships no JavaScript at all, so there is no decision to make about trusting any, and `GetAsset` serves nothing.

## Configuration

| Field | Required | Meaning |
| --- | --- | --- |
| `base_url` | yes | Where Karakeep serves, for example `https://karakeep.example.com` |
| `api_key` | yes | Settings, then API Keys. Sensitive, so it is entered in the UI and never read back |
| `curated_list` | no | The list whose subtree reaches the catalog. Defaults to `Dusk` |
| `include_archived` | no | Observe what you have already read. Defaults to off |
| `namespace` | no | What refs are namespaced by. Defaults to `karakeep` |

Configurations pointing at one instance share a budget and queue rather than racing a service that crawls pages and runs a search index in the same process.

`ValidateConfig` proves the key reaches the instance **and** that the curated list is really there, so a renamed list fails where it was named rather than as an ingest that quietly observes nothing.

## Reading is cheap on purpose

One request for the list catalogue, then one paginated request per curated list, with `includeContent=false` throughout.
Karakeep will happily return the entire crawled page body for every bookmark, which is megabytes each and which nothing here renders, so asking for it would be paying to throw it away on every poll.
The cost therefore scales with what you curated rather than with what you saved.

## Building

```sh
make build
make check
```

Tests run against a fake Karakeep and reach no instance.
`make live` reads a real one, and **only reads it**: a test run must never be able to change somebody's bookmarks, so the write paths are covered against the fake where a mistake costs nothing.

```sh
KARAKEEP_URL=https://karakeep.example.com KARAKEEP_API_KEY=... make live
```

## License

Apache 2.0, matching Dusk.
