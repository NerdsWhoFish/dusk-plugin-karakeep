// Package karakeep is everything that talks to a Karakeep instance: reading a
// curated slice of somebody's bookmarks into catalog entities, and saving,
// archiving, tagging, filing and deleting one.
//
// It holds no gRPC and no plugin machinery, so what a bookmark looks like in
// the catalog is testable against a fake server.
package karakeep

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultNamespace is what refs are namespaced by when nothing says otherwise.
const DefaultNamespace = "karakeep"

// DefaultCuratedList is the list whose subtree becomes the catalog. Karakeep
// holds everything somebody ever saved; this is how they say which of it is
// worth a catalog entry (ADR-0002).
const DefaultCuratedList = "Dusk"

// pageSize is what a paginated read asks for per request. Karakeep's own
// default is smaller, and a curated collection is meant to fit in very few
// pages.
const pageSize = 100

// Client reads and writes one Karakeep instance.
type Client struct {
	// BaseURL is where Karakeep serves, without a trailing slash.
	BaseURL string

	// APIKey authenticates. Karakeep has no anonymous read.
	APIKey string

	// Namespace is what refs are namespaced by, so two instances do not
	// collide in one catalog.
	Namespace string

	// CuratedList is the list whose subtree this plugin observes.
	CuratedList string

	// IncludeArchived observes what has already been read as well. Off by
	// default: an archive is where a bookmark goes to stop being interesting.
	IncludeArchived bool

	HTTP *http.Client
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) namespace() string {
	if c.Namespace != "" {
		return slug(c.Namespace)
	}
	return DefaultNamespace
}

func (c *Client) curatedList() string {
	if c.CuratedList != "" {
		return c.CuratedList
	}
	return DefaultCuratedList
}

// List is a Karakeep list. Lists nest through ParentID, which is empty for a
// top-level one.
type List struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ParentID    string `json:"parentId"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Type        string `json:"type"`
}

// Tag is one tag on a bookmark. AttachedBy is the field this plugin's whole
// curation argument rests on: "ai" is a machine guess, "human" is a decision.
type Tag struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AttachedBy string `json:"attachedBy"`
}

// Content is the crawled half of a bookmark, which Karakeep fills in itself.
type Content struct {
	Type        string `json:"type"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Favicon     string `json:"favicon"`
	Author      string `json:"author"`
	Publisher   string `json:"publisher"`
	CrawlStatus string `json:"crawlStatus"`
}

// Bookmark is the slice of a Karakeep bookmark the catalog and its actions
// need. The full crawled page body is deliberately not among it.
type Bookmark struct {
	ID         string `json:"id"`
	CreatedAt  string `json:"createdAt"`
	ModifiedAt string `json:"modifiedAt"`

	// Title is what somebody typed. Empty means the crawled one stands.
	Title string `json:"title"`

	Archived   bool   `json:"archived"`
	Favourited bool   `json:"favourited"`
	Note       string `json:"note"`
	Summary    string `json:"summary"`

	Tags    []Tag   `json:"tags"`
	Content Content `json:"content"`
}

// Name is the bookmark's best title, preferring what a person typed over what
// the crawler found.
func (b Bookmark) Name() string {
	if b.Title != "" {
		return b.Title
	}
	if b.Content.Title != "" {
		return b.Content.Title
	}
	if host := hostOf(b.Content.URL); host != "" {
		return host
	}
	return b.ID
}

// HumanTags are the tags a person attached. Everything else on a bookmark is a
// guess by Karakeep's tagger, and there are far more of those (ADR-0002).
func (b Bookmark) HumanTags() []string { return b.tagsAttachedBy("human") }

// AutoTags are the tags Karakeep's AI attached.
func (b Bookmark) AutoTags() []string { return b.tagsAttachedBy("ai") }

func (b Bookmark) tagsAttachedBy(who string) []string {
	var names []string
	for _, tag := range b.Tags {
		if tag.AttachedBy == who && tag.Name != "" {
			names = append(names, tag.Name)
		}
	}
	return names
}

type listsResponse struct {
	Lists      []List `json:"lists"`
	NextCursor string `json:"nextCursor"`
}

type bookmarksResponse struct {
	Bookmarks  []Bookmark `json:"bookmarks"`
	NextCursor string     `json:"nextCursor"`
}

// Lists returns every list on the instance.
func (c *Client) Lists(ctx context.Context) ([]List, error) {
	var all []List
	cursor := ""
	for {
		query := url.Values{}
		if cursor != "" {
			query.Set("cursor", cursor)
		}

		var page listsResponse
		if err := c.get(ctx, "/api/v1/lists", query, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Lists...)

		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
}

// BookmarksInList returns every bookmark filed directly in one list.
func (c *Client) BookmarksInList(ctx context.Context, listID string) ([]Bookmark, error) {
	var all []Bookmark
	cursor := ""
	for {
		query := url.Values{}
		query.Set("limit", fmt.Sprint(pageSize))

		// The crawled page body is megabytes per bookmark and nothing in the
		// catalog renders it, so asking for it would be paying to discard it.
		query.Set("includeContent", "false")
		if cursor != "" {
			query.Set("cursor", cursor)
		}

		var page bookmarksResponse
		if err := c.get(ctx, "/api/v1/lists/"+url.PathEscape(listID)+"/bookmarks", query, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Bookmarks...)

		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
}

// Bookmark reads one bookmark by its Karakeep id. This is what a ref carrying
// that id buys: one request rather than a walk of everything (ADR-0003).
func (c *Client) Bookmark(ctx context.Context, id string) (*Bookmark, error) {
	var found Bookmark
	query := url.Values{}
	query.Set("includeContent", "false")

	if err := c.get(ctx, "/api/v1/bookmarks/"+url.PathEscape(id), query, &found); err != nil {
		return nil, err
	}
	return &found, nil
}

// Saved reports whether a URL is already bookmarked, and returns the bookmark
// when it is. Karakeep answers 404 for one it does not have, which is an answer
// rather than a failure.
func (c *Client) Saved(ctx context.Context, target string) (*Bookmark, error) {
	query := url.Values{}
	query.Set("url", target)

	var found Bookmark
	switch err := c.get(ctx, "/api/v1/bookmarks/check-url", query, &found); {
	case errors.Is(err, ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &found, nil
}

// ErrNotFound is Karakeep answering "there is no such thing". Some callers
// treat that as an answer rather than as a failure.
var ErrNotFound = errors.New("karakeep: no such thing")

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.call(ctx, http.MethodGet, path, query, nil, out)
}

// call is every request this plugin makes. Karakeep answers a refusal as JSON
// with its own message, and reporting "400" instead would hide the sentence
// that says which field is wrong.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, payload any, out any) error {
	target := strings.TrimSuffix(c.BaseURL, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("karakeep: build the request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	response, err := c.httpClient().Do(request)
	if err != nil {
		return fmt.Errorf("karakeep: reach the instance: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("karakeep: read the answer: %w", err)
	}

	if response.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w at %s", ErrNotFound, path)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("karakeep: %s", refusal(raw, response.Status))
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("karakeep: %s answered %s: %s", path, response.Status, snippet(raw))
	}
	return nil
}

// refusal digs Karakeep's own words out of an error body, which name the field
// that is wrong where the status code names nothing.
func refusal(raw []byte, status string) string {
	var said struct {
		Message string `json:"message"`
		Error   string `json:"error"`
		Issues  []struct {
			Message string   `json:"message"`
			Path    []string `json:"path"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(raw, &said); err != nil {
		return "answered " + status + ": " + snippet(raw)
	}

	switch {
	case said.Message != "":
		return said.Message
	case said.Error != "":
		return said.Error
	}

	problems := make([]string, 0, len(said.Issues))
	for _, issue := range said.Issues {
		if len(issue.Path) > 0 {
			problems = append(problems, strings.Join(issue.Path, ".")+": "+issue.Message)
			continue
		}
		problems = append(problems, issue.Message)
	}
	if len(problems) > 0 {
		return strings.Join(problems, "; ")
	}
	return "answered " + status
}

// snippet keeps a diagnostic short enough for a log line, while still naming
// something the operator can act on.
func snippet(raw []byte) string {
	const limit = 200
	if len(raw) > limit {
		return string(raw[:limit]) + "..."
	}
	return string(raw)
}

func hostOf(target string) string {
	parsed, err := url.Parse(target)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(parsed.Host, "www.")
}

// slug makes a config-supplied namespace safe to put in a ref. Ids are never
// slugged: mangling one would break the round trip ADR-0003 relies on.
func slug(name string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		default:
			return '-'
		}
	}, name)
	return strings.Trim(cleaned, "-")
}
