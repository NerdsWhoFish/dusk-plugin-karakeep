# 3. A ref carries the Karakeep id, not a slug of the title

Date: 2026-08-13

## Status

Accepted

## Context and Problem Statement

A ref is `kind:namespace/name`, and it is the one field the entity schema calls effectively permanent.
It is the stable identity, the correlation key across sources, and the string every action arrives holding.

The two plugins written before this one answered the `name` half from meaningful data and both paid for it in the same place.
`dusk-plugin-airtrail` builds a flight's name from where and when it went, and notes that changing either renames it.
`dusk-plugin-music-assistant` slugs a player's name and states plainly that a ref is resolved against the server and never parsed, because `ma_Kitchen Speaker` becomes `ma-kitchen-speaker` and there is no way back.

Both therefore read the **entire** list of things from the upstream system on every action, and match.

A bookmark makes the trade sharper in both directions.
Its meaningful fields are its title and its URL, and Karakeep lets a person edit both.
Its URL slugs to something long, ugly and occasionally colliding.
And it has an id, `oq2sb6wp8evbw26c3a7l6voj`, which is already lower case alphanumeric and therefore already ref-safe with no transformation at all.

## Considered Options

1. **A slug of the title**, which is what a human would search for.
2. **A slug of the URL's host and path**, which is closest to the bookmark's real identity.
3. **The Karakeep id.**
4. **A hybrid**: a readable slug with the id appended to disambiguate.

## Decision Outcome

Chosen: **option 3**.

`bookmark:karakeep/oq2sb6wp8evbw26c3a7l6voj`, and the same for a list.

**The deciding argument is that it round trips.**
Because the name half is Karakeep's own id and nothing was slugged away, `IDFrom` reads it back out, and an action finds its subject with one `GET /api/v1/bookmarks/{id}`.
The alternative is what both earlier plugins do: fetch everything, then match.
Against a curated subtree that is one request per curated list plus the list catalogue, every time anybody archives one bookmark.
[ADR-0017](https://github.com/NerdsWhoFish/dusk/blob/main/adr/0017-engineering-policy.md) asks for the API cost of anything that touches an upstream system to be stated, and "constant" beats "proportional to the collection" without needing an argument about how large the collection is.

The second argument is that it is the only genuinely permanent option.
A title is edited, a URL is corrected, and under options 1 or 2 either edit is a delete and a create in the catalog: the old entity disappears, notes attached to it point at nothing, and the history of a thing that never moved is split in two.
A Karakeep id survives everything except deleting the bookmark, which is the one event where losing the identity is correct.

Nothing legible is actually lost.
The bookmark's title is its `title`, its URL is a `url` attribute that Dusk renders as the visit link at the top of the entity page, and both the URL and the lists it is filed under are written into the `description`, which is what `search` reads.
So a bookmark is found by typing its name or its domain; the ref is simply not the thing anybody looks it up by.

**An id that would not survive a ref is dropped rather than mangled.**
If Karakeep ever issued an id containing `/` or `:`, slugging it would break the round trip this whole decision rests on, so such a bookmark is skipped instead.
Karakeep's ids are cuid2, so this has never fired, and it is cheaper than discovering the assumption later.

## Consequences

### Good

- One request per action instead of a full walk, and no cache to go stale behind somebody's edit.
- Renaming a bookmark, correcting its URL, or moving it between lists leaves its identity alone, so nothing attached to it is orphaned.
- No slugging means no collisions to resolve and no lossy transformation to document.
- A ref of the wrong kind or the wrong namespace is refused by inspection, before any request is made, so an action pointed at a list cannot be handed to an endpoint expecting a bookmark.

### Bad

- **The ref is unreadable.** `bookmark:karakeep/oq2sb6wp8evbw26c3a7l6voj` tells a human nothing, and every other kind in the catalog is readable. Somebody scanning a relation list, a log line or an approval prompt sees an identifier they have to look up, and refs appear in all three.
- A ref cannot be typed from memory or guessed, so `get` always follows a `search`.
- Correlation with any future source that observes the same URLs is impossible, because nothing else in the world knows a Karakeep id. A URL-derived name would have correlated; this cannot.
- The decision is effectively irreversible. Changing the ref scheme later renames every bookmark in the catalog at once, which is exactly the churn it was chosen to avoid.

### Rejected because

- **Option 1** is unstable in the most ordinary way possible: editing a bookmark's title is a thing people do to bookmarks, and here it would destroy and recreate the entity. Titles also collide constantly, because a saved link is often titled whatever the site called itself.
- **Option 2** is the closest thing to a bookmark's true identity and was the runner up. It was rejected on three counts: a URL with a query string slugs to something enormous, distinct URLs can slug to the same name once every separator becomes a hyphen, and Karakeep permits editing the URL, so it is not actually immutable either. It would have bought correlation across sources, which is a real loss and is recorded above.
- **Option 4** gets the bad half of both. It is still unstable, because the readable half changes when the title does, so either the ref moves anyway or the readable half is a lie that no longer matches the title. A ref that is *nearly* readable invites people to read it.
