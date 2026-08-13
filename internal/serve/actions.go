package serve

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	duskv1alpha1 "github.com/NerdsWhoFish/dusk-plugin-sdk/gen/dusk/v1alpha1"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/pkg/karakeep"
)

// The actions this plugin offers. Saving is about the collection rather than
// about any one bookmark, because the bookmark does not exist yet.
const (
	ActionSave     = "save_bookmark"
	ActionArchive  = "archive_bookmark"
	ActionTag      = "tag_bookmark"
	ActionFile     = "file_bookmark"
	ActionUnfile   = "unfile_bookmark"
	ActionAnnotate = "annotate_bookmark"
	ActionDelete   = "delete_bookmark"
)

func actions() []*duskv1alpha1.ActionDescriptor {
	bookmark := []string{karakeep.KindBookmark}

	return []*duskv1alpha1.ActionDescriptor{
		{
			Name:        ActionSave,
			Description: "Save a URL to Karakeep. It is crawled afterwards, and it only reaches the catalog once it is filed in a curated list.",
			Class:       duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,

			// A search is what witnesses that the URL is not already saved,
			// which is the duplicate this gate exists to catch.
			ProofFrom: "search",
			ParamsSchema: schema(object{
				"url":  required("The URL to save"),
				"note": optional("A note to keep with it"),
				"list": optional("A curated list to file it in, by name. Without one it stays out of the catalog"),
			}),
		},
		{
			Name:           ActionArchive,
			Description:    "Mark a bookmark read, or put it back. Karakeep keeps everything about an archived bookmark, so this is recoverable.",
			Class:          duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
			ProofFrom:      "get",
			AppliesToKinds: bookmark,
			ParamsSchema: schema(object{
				"archived": boolean("True to archive it, false to bring it back. Defaults to true"),
			}),
		},
		{
			Name:           ActionTag,
			Description:    "Attach tags to a bookmark, as a person rather than as the AI tagger. Any tag Karakeep does not have is created.",
			Class:          duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
			ProofFrom:      "get",
			AppliesToKinds: bookmark,
			ParamsSchema: schema(object{
				"tags": required("Tag names, comma separated"),
			}),
		},
		{
			Name:           ActionAnnotate,
			Description:    "Replace the note kept with a bookmark. Whatever was there before is gone.",
			Class:          duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
			ProofFrom:      "get",
			AppliesToKinds: bookmark,
			ParamsSchema: schema(object{
				"note": required("The note to keep with it"),
			}),
		},
		{
			Name:           ActionFile,
			Description:    "Put a bookmark in a list, by name. Filing it in a curated list is how it enters the catalog.",
			Class:          duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
			ProofFrom:      "get",
			AppliesToKinds: bookmark,
			ParamsSchema: schema(object{
				"list": required("The list to file it in, by name"),
			}),
		},
		{
			Name: ActionUnfile,

			// Not destructive, and the description has to say why, because the
			// entity vanishing looks exactly like a deletion from the catalog.
			Description:    "Take a bookmark out of a list, by name. The bookmark stays in Karakeep, but taking it out of its last curated list removes it from the catalog until it is filed again.",
			Class:          duskv1alpha1.ActionClass_ACTION_CLASS_MUTATING,
			ProofFrom:      "get",
			AppliesToKinds: bookmark,
			ParamsSchema: schema(object{
				"list": required("The list to take it out of, by name"),
			}),
		},
		{
			Name:           ActionDelete,
			Description:    "Delete a bookmark from Karakeep, with its tags, highlights and archived copy. It is gone from Karakeep, not only from the catalog.",
			Class:          duskv1alpha1.ActionClass_ACTION_CLASS_DESTRUCTIVE,
			ProofFrom:      "get",
			AppliesToKinds: bookmark,
		},
	}
}

// object is one action's parameters, described once so the JSON Schema an agent
// fills in and the form Dusk renders from it stay the same thing.
type object map[string]property

type property struct {
	kind     string
	about    string
	required bool
}

func required(about string) property { return property{kind: "string", about: about, required: true} }
func optional(about string) property { return property{kind: "string", about: about} }
func boolean(about string) property  { return property{kind: "boolean", about: about} }

func schema(fields object) *structpb.Struct {
	properties := map[string]any{}
	var mandatory []string

	for name, field := range fields {
		properties[name] = map[string]any{"type": field.kind, "description": field.about}
		if field.required {
			mandatory = append(mandatory, name)
		}
	}
	sort.Strings(mandatory)

	built := map[string]any{"type": "object", "properties": properties}
	if len(mandatory) > 0 {
		built["required"] = asAny(mandatory)
	}

	shape, err := structpb.NewStruct(built)
	if err != nil {
		return nil
	}
	return shape
}

func asAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

// DryRun says what would happen. Everything but saving reads the bookmark
// first, so the preview names the real one rather than repeating the ref back.
func (s *Server) DryRun(ctx context.Context, request *duskv1alpha1.DryRunRequest) (*duskv1alpha1.DryRunResponse, error) {
	settings, fieldErrors := readConfig(request.GetConfig())
	if len(fieldErrors) > 0 {
		return &duskv1alpha1.DryRunResponse{Supported: false, Summary: "Karakeep is not configured"}, nil
	}

	client := s.connect()(settings)
	params := request.GetParams().AsMap()

	if request.GetAction() == ActionSave {
		target := text(params["url"])
		saved, err := client.Saved(ctx, target)
		if err != nil {
			// Not a preview of saving it. Whoever is approving needs to know the
			// duplicate check never ran, rather than be told it came back clean.
			return &duskv1alpha1.DryRunResponse{Supported: true, Summary: err.Error()}, nil
		}
		if saved != nil {
			return preview("do nothing: " + target + " is already saved as " + saved.Name()), nil
		}
		return preview("save " + target + filedIn(params)), nil
	}

	found, err := s.find(ctx, client, request.GetRef())
	if err != nil {
		return &duskv1alpha1.DryRunResponse{Supported: true, Summary: err.Error()}, nil
	}
	name := found.Name()

	switch request.GetAction() {
	case ActionArchive:
		if !archiving(params) {
			return preview("bring " + name + " back out of the archive"), nil
		}
		return preview("archive " + name + ", which keeps it and everything on it"), nil

	case ActionTag:
		return preview("tag " + name + " with " + strings.Join(names(params["tags"]), ", ")), nil

	case ActionAnnotate:
		if found.Note != "" {
			return preview("replace the note on " + name + ", which currently says " + quoted(found.Note)), nil
		}
		return preview("note " + quoted(text(params["note"])) + " on " + name), nil

	case ActionFile, ActionUnfile:
		list, err := client.FindList(ctx, text(params["list"]))
		if err != nil {
			return &duskv1alpha1.DryRunResponse{Supported: true, Summary: err.Error()}, nil
		}
		if request.GetAction() == ActionFile {
			return preview("put " + name + " in " + list.Name), nil
		}
		return preview("take " + name + " out of " + list.Name + ", leaving it in Karakeep"), nil

	case ActionDelete:
		return preview("delete " + name + " from Karakeep entirely, along with its tags and highlights"), nil
	}

	return &duskv1alpha1.DryRunResponse{
		Supported: false,
		Summary:   fmt.Sprintf("this plugin has no action named %q", request.GetAction()),
	}, nil
}

func preview(summary string) *duskv1alpha1.DryRunResponse {
	return &duskv1alpha1.DryRunResponse{Supported: true, Summary: summary}
}

// Invoke runs one action against the instance the host resolved, which is the
// Karakeep the target actually lives in.
func (s *Server) Invoke(ctx context.Context, request *duskv1alpha1.InvokeRequest) (*duskv1alpha1.InvokeResponse, error) {
	settings, fieldErrors := readConfig(request.GetConfig())
	if len(fieldErrors) > 0 {
		return nil, status.Errorf(codes.InvalidArgument, "incomplete configuration: %v", fieldErrors)
	}

	client := s.connect()(settings)
	params := request.GetParams().AsMap()
	ref := request.GetRef()

	switch request.GetAction() {
	case ActionSave:
		return s.save(ctx, client, params)

	case ActionArchive:
		id, err := client.IDFrom(karakeep.KindBookmark, ref)
		if err != nil {
			return refused(err), nil
		}
		if err := client.Archive(ctx, id, archiving(params)); err != nil {
			return refused(err), nil
		}
		if !archiving(params) {
			return did("brought it back out of the archive", ref), nil
		}
		return did("archived it", ref), nil

	case ActionTag:
		id, err := client.IDFrom(karakeep.KindBookmark, ref)
		if err != nil {
			return refused(err), nil
		}
		tags := names(params["tags"])
		if err := client.Tag(ctx, id, tags); err != nil {
			return refused(err), nil
		}
		return did("tagged it "+strings.Join(tags, ", "), ref), nil

	case ActionAnnotate:
		id, err := client.IDFrom(karakeep.KindBookmark, ref)
		if err != nil {
			return refused(err), nil
		}
		if err := client.Annotate(ctx, id, text(params["note"])); err != nil {
			return refused(err), nil
		}
		return did("replaced the note on it", ref), nil

	case ActionFile, ActionUnfile:
		return s.refile(ctx, client, request.GetAction(), ref, params)

	case ActionDelete:
		id, err := client.IDFrom(karakeep.KindBookmark, ref)
		if err != nil {
			return refused(err), nil
		}
		if err := client.Delete(ctx, id); err != nil {
			return refused(err), nil
		}
		return did("deleted it from Karakeep", ref), nil
	}

	return nil, status.Errorf(codes.NotFound, "this plugin has no action named %q", request.GetAction())
}

// save records a URL and files it, because a bookmark nothing curates is saved
// in Karakeep and invisible in the catalog, which reads as the action failing.
func (s *Server) save(ctx context.Context, client *karakeep.Client, params map[string]any) (*duskv1alpha1.InvokeResponse, error) {
	target := text(params["url"])
	saved, err := client.Save(ctx, target, text(params["note"]))
	if err != nil {
		return refused(err), nil
	}

	ref := client.Ref(karakeep.KindBookmark, saved.ID)
	wanted := text(params["list"])
	if wanted == "" {
		return &duskv1alpha1.InvokeResponse{
			Done: true, Ok: true,
			Message: "saved " + target + ". It is in Karakeep but in no curated list, so the catalog will not hold it",
			Detail:  detail(map[string]any{"ref": ref, "url": target}),
		}, nil
	}

	list, err := client.FindList(ctx, wanted)
	if err != nil {
		return &duskv1alpha1.InvokeResponse{
			Done: true, Ok: false,
			Message: "saved " + target + " but could not file it: " + err.Error(),
			Changed: []string{ref},
		}, nil
	}
	if err := client.File(ctx, list.ID, saved.ID); err != nil {
		return &duskv1alpha1.InvokeResponse{
			Done: true, Ok: false,
			Message: "saved " + target + " but could not file it: " + err.Error(),
			Changed: []string{ref},
		}, nil
	}

	return &duskv1alpha1.InvokeResponse{
		Done: true, Ok: true,
		Message: "saved " + target + " and filed it in " + list.Name,
		Changed: []string{ref, client.Ref(karakeep.KindList, list.ID)},
		Detail:  detail(map[string]any{"ref": ref, "url": target, "list": list.Name}),
	}, nil
}

func (s *Server) refile(ctx context.Context, client *karakeep.Client, action, ref string, params map[string]any) (*duskv1alpha1.InvokeResponse, error) {
	id, err := client.IDFrom(karakeep.KindBookmark, ref)
	if err != nil {
		return refused(err), nil
	}

	list, err := client.FindList(ctx, text(params["list"]))
	if err != nil {
		return refused(err), nil
	}

	// The list is named alongside the bookmark, because its own count changed
	// and a catalog still showing the old one is wrong about both.
	changed := []string{ref, client.Ref(karakeep.KindList, list.ID)}

	if action == ActionFile {
		if err := client.File(ctx, list.ID, id); err != nil {
			return refused(err), nil
		}
		return did("put it in "+list.Name, changed...), nil
	}

	if err := client.Unfile(ctx, list.ID, id); err != nil {
		return refused(err), nil
	}
	return did("took it out of "+list.Name+", leaving it in Karakeep", changed...), nil
}

// find resolves a ref to the bookmark it names, in one request, because the ref
// carries Karakeep's own id (ADR-0003).
func (s *Server) find(ctx context.Context, client *karakeep.Client, ref string) (*karakeep.Bookmark, error) {
	id, err := client.IDFrom(karakeep.KindBookmark, ref)
	if err != nil {
		return nil, err
	}
	return client.Bookmark(ctx, id)
}

func did(message string, changed ...string) *duskv1alpha1.InvokeResponse {
	return &duskv1alpha1.InvokeResponse{Done: true, Ok: true, Message: message, Changed: changed}
}

// refused answers rather than erroring. A rejected write is a fact about what
// was asked for, and Karakeep's own message names the field that is wrong.
func refused(err error) *duskv1alpha1.InvokeResponse {
	return &duskv1alpha1.InvokeResponse{Done: true, Ok: false, Message: err.Error()}
}

func (s *Server) Status(context.Context, *duskv1alpha1.StatusRequest) (*duskv1alpha1.StatusResponse, error) {
	return nil, status.Error(codes.Unimplemented,
		"the karakeep plugin runs nothing asynchronously, so there is no handle to poll")
}

// archiving defaults to true, so "archive this" needs no argument and putting
// something back is the case somebody has to ask for.
func archiving(params map[string]any) bool {
	value, given := params["archived"]
	if !given {
		return true
	}
	if asked, ok := value.(bool); ok {
		return asked
	}
	return text(value) != "false"
}

func names(value any) []string {
	var found []string
	for _, part := range strings.Split(text(value), ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			found = append(found, trimmed)
		}
	}
	return found
}

func filedIn(params map[string]any) string {
	if list := text(params["list"]); list != "" {
		return " and file it in " + list
	}
	return ", leaving it out of the catalog until it is filed"
}

func quoted(said string) string {
	const limit = 60
	if len(said) > limit {
		said = said[:limit] + "..."
	}
	return `"` + said + `"`
}

func text(value any) string {
	if value == nil {
		return ""
	}
	if got, ok := value.(string); ok {
		return got
	}
	return fmt.Sprint(value)
}

func detail(fields map[string]any) *structpb.Struct {
	built, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return built
}
