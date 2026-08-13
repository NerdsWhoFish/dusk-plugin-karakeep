package karakeep

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// attachedByHuman is what this plugin writes on a tag it attaches. The other
// value is "ai", which is the half this plugin discards as machine noise, so
// writing it would mean filing its own approved work in the bin (ADR-0002).
const attachedByHuman = "human"

// Save records a new bookmark and returns it. Karakeep crawls the URL after
// answering, so the title and description arrive later.
func (c *Client) Save(ctx context.Context, target, note string) (*Bookmark, error) {
	if _, err := url.ParseRequestURI(target); err != nil {
		return nil, fmt.Errorf("karakeep: %q is not a URL that can be saved", target)
	}

	payload := map[string]any{"type": "link", "url": target, "source": "api"}
	if note != "" {
		payload["note"] = note
	}

	var saved Bookmark
	if err := c.call(ctx, http.MethodPost, "/api/v1/bookmarks", nil, payload, &saved); err != nil {
		return nil, err
	}
	return &saved, nil
}

// Archive marks a bookmark read, or puts it back. Karakeep keeps an archived
// bookmark and everything on it, so this is a flag rather than a removal.
func (c *Client) Archive(ctx context.Context, id string, archived bool) error {
	return c.update(ctx, id, map[string]any{"archived": archived})
}

// Annotate replaces the owner's own note on a bookmark.
func (c *Client) Annotate(ctx context.Context, id, note string) error {
	return c.update(ctx, id, map[string]any{"note": note})
}

func (c *Client) update(ctx context.Context, id string, fields map[string]any) error {
	return c.call(ctx, http.MethodPatch, "/api/v1/bookmarks/"+url.PathEscape(id), nil, fields, nil)
}

// Tag attaches tags by name, creating any Karakeep does not have.
func (c *Client) Tag(ctx context.Context, id string, names []string) error {
	return c.tag(ctx, http.MethodPost, id, names)
}

// Untag detaches tags by name.
func (c *Client) Untag(ctx context.Context, id string, names []string) error {
	return c.tag(ctx, http.MethodDelete, id, names)
}

func (c *Client) tag(ctx context.Context, method, id string, names []string) error {
	tags := make([]map[string]any, 0, len(names))
	for _, name := range names {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			tags = append(tags, map[string]any{"tagName": trimmed, "attachedBy": attachedByHuman})
		}
	}
	if len(tags) == 0 {
		return fmt.Errorf("karakeep: no tag was named")
	}

	path := "/api/v1/bookmarks/" + url.PathEscape(id) + "/tags"
	return c.call(ctx, method, path, nil, map[string]any{"tags": tags}, nil)
}

// File puts a bookmark in a list. Doing this to a curated list is how a
// bookmark enters the catalog at all.
func (c *Client) File(ctx context.Context, listID, bookmarkID string) error {
	return c.call(ctx, http.MethodPut, listPath(listID, bookmarkID), nil, nil, nil)
}

// Unfile takes a bookmark out of a list. The bookmark survives; only its place
// in that list goes, which for a curated list means it leaves the catalog.
func (c *Client) Unfile(ctx context.Context, listID, bookmarkID string) error {
	return c.call(ctx, http.MethodDelete, listPath(listID, bookmarkID), nil, nil, nil)
}

func listPath(listID, bookmarkID string) string {
	return "/api/v1/lists/" + url.PathEscape(listID) + "/bookmarks/" + url.PathEscape(bookmarkID)
}

// Delete removes a bookmark from Karakeep entirely, along with its tags, its
// highlights and everything crawled for it.
func (c *Client) Delete(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/api/v1/bookmarks/"+url.PathEscape(id), nil, nil, nil)
}

// FindList resolves a list by name across the whole instance, refusing an
// ambiguous name rather than guessing which one was meant.
func (c *Client) FindList(ctx context.Context, name string) (*List, error) {
	lists, err := c.Lists(ctx)
	if err != nil {
		return nil, err
	}
	return findList(lists, name)
}
