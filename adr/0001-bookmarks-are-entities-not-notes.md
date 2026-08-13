# 1. Bookmarks are entities, not notes

Date: 2026-08-13

## Status

Accepted

## Context and Problem Statement

Dusk's roadmap describes this plugin as "bookmarks and reading as catalog notes".
That phrasing names a shape, and the shape is worth arguing with before building it.

Dusk has two things a plugin could produce.
An **entity** is a thing in the catalog: it has a `ref`, it takes part in relations, and actions are invoked against it.
A **note** is curated knowledge attached to entities, of a kind like `gotcha`, `runbook`, `howto`, `decision`, `incident`, `todo` or `idea`.

`IngestBatch` has a `notes` field, so the protocol appears to allow either.

It does not.
Dusk's host reads `entities` and `relations` off an ingest batch and nothing else, so a plugin that returns notes has them discarded without a warning.
The gap is three deep, not one:

- `internal/plugin/host.go` collects `batch.GetEntities()` and `batch.GetRelations()` from each streamed response.
  `GetNotes()` and `GetObservations()` are never called.
- `internal/ingest.Observation`, the type that carries a run's findings to the store, has only `Entities` and `Relations` fields.
  There is nowhere for a note to be put even if the host collected one.
- The store's `Put` does take notes, and the ingest path passes `nil` for them.

So the field exists on the wire, the index can hold the value, and the two are not connected.

## Considered Options

1. **Emit bookmarks as notes**, as the roadmap line reads, and wait for the host to grow support.
2. **Emit bookmarks as entities**, and treat the notes wording as a description of subject matter rather than of shape.
3. **Emit both**: entities for the graph, plus a note per bookmark carrying the owner's own annotation.
4. **Emit entities now, and a note later**, once the host reads them, for the annotation only.

## Decision Outcome

Chosen: **option 4**, which is option 2 today with the later half written down rather than assumed.

Bookmarks are emitted as entities of kind `bookmark`, and the lists holding them as entities of kind `bookmark-list`.

**The shipping constraint is real but it is not the argument.**
Even with a host that read `batch.notes` perfectly, a bookmark would be the wrong thing to send as one.

A note has no `ref` of its own.
It has `refs`, a list of the entities it is *about*.
Nothing in Dusk can target a note with `invoke`, because there is no identity to name, so `delete_bookmark` would have nothing to aim at and neither would `archive_bookmark`.
Every action in this plugin exists because a bookmark is a thing you do something to, and notes give that up completely.

A note also cannot be related.
The one interesting structural fact about a bookmark collection is which list somebody filed a link in, and that is a relation between two entities.
As notes, a list would be a string repeated across a hundred bodies rather than a node with edges.

And the two have incompatible lifetimes.
[ADR-0031](https://github.com/NerdsWhoFish/dusk/blob/main/adr/0031-notes-are-files.md) makes a note a **file in a git repository**, whose id is its path, written into the config repository's `.dusk/` directory.
An observation is the opposite: it lives in a synthetic `refs/dusk/observed` scope, it is complete by contract, and every run replaces the last one wholesale.
An ingester emitting notes would therefore either rewrite them from scratch on every poll, silently reverting a `status: done` somebody set by hand, or commit to git on a timer and turn the config repository's history into a bookmark sync log.

### The one thing that really is a note

A Karakeep bookmark carries an optional `note`, which is the owner's own sentence about why they kept it.
That *is* knowledge attached to a thing, which is exactly what a note is for, and it is the only part of a bookmark that would be right to send as one.

Until the host reads `batch.notes` it rides as an attribute named `note` on the bookmark entity, so nothing is lost and no data has to be re-fetched later.

### What core would need for the later half to work

Written down precisely, because "later" and "forgotten" look identical from outside:

1. `ingest.Observation` gains a `Notes []*duskv1alpha1.Note` field.
2. `plugin.Running.observe` appends `batch.GetNotes()` into it, alongside entities and relations.
3. `ingest.Run` passes `observed.Notes` to `store.Put` instead of `nil`, having stamped provenance on each the way it already stamps entities and relations.
4. A decision, which is the part that is not mechanical: an observed note needs an id that is stable across runs without being a path in a repository, and a rule for what happens when a human edits or closes one that the next observation will overwrite.
   [ADR-0031](https://github.com/NerdsWhoFish/dusk/blob/main/adr/0031-notes-are-files.md) settled ids by making them paths, and that answer does not reach observations.

Steps 1 to 3 are an afternoon.
Step 4 is the actual work, and it belongs in the Dusk repository as its own ADR rather than being invented here.

## Consequences

### Good

- A bookmark gets a `ref`, so `get`, `search`, `neighbors` and `invoke` all reach it, and every action in this plugin has something to target.
- Lists become nodes, so "what did I file under Runbooks" is a graph query rather than a string match.
- Nothing is silently discarded. A plugin emitting notes today would look like it worked, poll after poll, and produce nothing.
- The owner's own annotation survives as an attribute, so moving it to a real note later is a change of shape rather than a re-fetch.

### Bad

- **The catalog gains a kind that is not infrastructure.** Dusk describes services, hosts and datastores, and `bookmark` sits oddly beside them. This is a real cost and [ADR-0002](0002-only-the-curated-subtree-is-observed.md) is largely about containing it.
- The owner's note is an attribute, so it does not rank, does not carry a note kind, and is not returned by the `note` tool. Somebody looking for their own annotations will not find them where notes live.
- A bookmark cannot be attached to the service it documents, which is the genuinely valuable link and the thing a note would have given for free through `Note.refs`. A `documents` relation would need the plugin to resolve refs it does not own, and guessing which service a URL is about is worse than not trying.
- This plugin now depends on a host behaviour that is not written down anywhere in the contract. The proto advertises `notes`, and a future author will read the proto and reach the same trap.

### Rejected because

- **Option 1** produces a plugin that runs, reports success, and puts nothing in the catalog. Every subsequent problem would be debugged in the wrong repository.
- **Option 2** alone is the same decision without the follow-up written down, which is how a deferral becomes an omission.
- **Option 3** sends notes the host discards. It costs the same as option 1 and hides the failure inside a plugin that otherwise works, which is worse than failing outright.
