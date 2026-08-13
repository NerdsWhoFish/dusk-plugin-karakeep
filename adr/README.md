# Architecture Decision Records

Decisions are recorded as [MADR](https://adr.github.io/madr/) records: context, considered options, decision, and consequences both good and bad.

**The value is the rejected alternatives and the reasoning**, not the decision itself.
That is what stops the same argument happening again in six months.

Decisions about the plugin contract itself live in the [Dusk repository](https://github.com/NerdsWhoFish/dusk/blob/main/adr/README.md), not here.
These are about this plugin.

## Index

| # | Decision | In one line |
| --- | --- | --- |
| [0001](0001-bookmarks-are-entities-not-notes.md) | Bookmarks are entities, not notes | The roadmap said notes and the host discards them, but notes were the wrong shape anyway: no ref means no action target and no relations. What core would need is written down |
| [0002](0002-only-the-curated-subtree-is-observed.md) | Only bookmarks under a named list are observed | Lists are the only human signal in a Karakeep collection: on a real instance 83% of tag attachments came from the AI tagger. A missing curated list fails rather than answering empty |
| [0003](0003-a-ref-carries-the-karakeep-id.md) | A ref carries the Karakeep id, not a slug | Unreadable, and it round trips, so an action finds its subject in one request instead of walking the collection. Editing a title no longer destroys the entity |
