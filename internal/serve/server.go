// Package serve implements PluginService over the socket the host provides.
package serve

import (
	"context"
	"strconv"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	duskv1alpha1 "github.com/NerdsWhoFish/dusk-plugin-sdk/gen/dusk/v1alpha1"

	"github.com/NerdsWhoFish/dusk-plugin-karakeep/pkg/karakeep"
)

// PluginID names this plugin to the host and scopes its observations. It is
// the same string the batch stamps its provenance with, kept in one place so
// the two cannot drift.
const PluginID = karakeep.PluginID

// SchemaVersion is the contract this plugin was compiled against.
const SchemaVersion = "v1alpha1"

// Connect opens a Karakeep client. Injectable so tests need no instance.
type Connect func(settings Settings) *karakeep.Client

// Server implements duskv1alpha1.PluginServiceServer.
type Server struct {
	duskv1alpha1.UnimplementedPluginServiceServer

	Version string
	Connect Connect
}

func (s *Server) connect() Connect {
	if s.Connect != nil {
		return s.Connect
	}
	return func(settings Settings) *karakeep.Client {
		return &karakeep.Client{
			BaseURL:         settings.BaseURL,
			APIKey:          settings.APIKey,
			Namespace:       settings.Namespace,
			CuratedList:     settings.CuratedList,
			IncludeArchived: settings.IncludeArchived,
		}
	}
}

// Describe declares what this plugin emits, what it needs, what can be done to
// a bookmark, and the views it contributes.
func (s *Server) Describe(context.Context, *duskv1alpha1.DescribeRequest) (*duskv1alpha1.DescribeResponse, error) {
	return &duskv1alpha1.DescribeResponse{
		PluginId:      PluginID,
		Version:       s.Version,
		SchemaVersion: SchemaVersion,
		EmitsKinds:    []string{karakeep.KindBookmark, karakeep.KindList},
		ConfigFields:  configFields(),
		Actions:       actions(),
		Ui:            views(),

		// Karakeep publishes no quota, so this is not about respecting one. It
		// is so two configurations of one instance queue instead of racing a
		// service that crawls and indexes in the same process.
		Budget: &duskv1alpha1.SourceBudget{KeyFields: []string{"base_url"}, MaxConcurrent: 1},
	}, nil
}

// views are declared rather than drawn. A bookmark is fields, and a table of
// fields needs no JavaScript from this plugin and therefore no decision about
// trusting any (ADR-0020's first tier).
func views() []*duskv1alpha1.UIContribution {
	return []*duskv1alpha1.UIContribution{
		{
			Title:          "This bookmark",
			AppliesToKinds: []string{karakeep.KindBookmark},
			Spec: &duskv1alpha1.ViewSpec{
				Layout: duskv1alpha1.ViewLayout_VIEW_LAYOUT_BADGES,
				Empty:  "Nothing is recorded about this bookmark.",
				Fields: []*duskv1alpha1.ViewField{
					{Source: "domain", Label: "Site", Format: duskv1alpha1.ViewFormat_VIEW_FORMAT_CODE},
					{Source: "type", Label: "Kind", Format: duskv1alpha1.ViewFormat_VIEW_FORMAT_BADGE},
					{Source: "lists", Label: "Filed under"},
					{Source: "tags", Label: "Tagged"},
					{Source: "saved", Label: "Saved", Format: duskv1alpha1.ViewFormat_VIEW_FORMAT_TIMESTAMP},
					{Source: "author", Label: "By"},
					{Source: "note", Label: "Note"},
				},
			},
		},
		{
			Title:          "This list",
			AppliesToKinds: []string{karakeep.KindList},
			Spec: &duskv1alpha1.ViewSpec{
				Layout: duskv1alpha1.ViewLayout_VIEW_LAYOUT_BADGES,
				Empty:  "Nothing is recorded about this list.",
				Fields: []*duskv1alpha1.ViewField{
					{Source: "icon", Label: "Icon"},
					{Source: "bookmarks", Label: "Bookmarks"},
					{Source: "url", Label: "In Karakeep", Format: duskv1alpha1.ViewFormat_VIEW_FORMAT_CODE},
				},
			},
		},
	}
}

func configFields() []*duskv1alpha1.ConfigField {
	return []*duskv1alpha1.ConfigField{
		{
			Name:     "base_url",
			Label:    "Karakeep URL",
			Help:     "Where Karakeep serves, for example https://karakeep.example.com",
			Type:     duskv1alpha1.ConfigFieldType_CONFIG_FIELD_TYPE_STRING,
			Required: true,
		},
		{
			Name:      "api_key",
			Label:     "API key",
			Help:      "Settings, then API Keys. Karakeep has no anonymous read. Entered here and never read back.",
			Type:      duskv1alpha1.ConfigFieldType_CONFIG_FIELD_TYPE_STRING,
			Required:  true,
			Sensitive: true,
		},
		{
			Name:         "curated_list",
			Label:        "Curated list",
			Help:         "Only bookmarks in this list, or any list under it, reach the catalog. Everything else stays in Karakeep.",
			Type:         duskv1alpha1.ConfigFieldType_CONFIG_FIELD_TYPE_STRING,
			DefaultValue: karakeep.DefaultCuratedList,
		},
		{
			Name:         "include_archived",
			Label:        "Include archived",
			Help:         "Observe what has already been read. Off by default: an archive is where a bookmark goes to stop being interesting.",
			Type:         duskv1alpha1.ConfigFieldType_CONFIG_FIELD_TYPE_BOOL,
			DefaultValue: "false",
		},
		{
			Name:         "namespace",
			Label:        "Namespace",
			Help:         "What refs are namespaced by. Defaults to karakeep.",
			Type:         duskv1alpha1.ConfigFieldType_CONFIG_FIELD_TYPE_STRING,
			DefaultValue: karakeep.DefaultNamespace,
		},
	}
}

// ValidateConfig proves the key reaches Karakeep and that the curated list is
// really there, so a renamed list fails where it was named rather than as an
// ingest that quietly observes nothing.
func (s *Server) ValidateConfig(ctx context.Context, request *duskv1alpha1.ValidateConfigRequest) (*duskv1alpha1.ValidateConfigResponse, error) {
	settings, fieldErrors := readConfig(request.GetConfig())
	if len(fieldErrors) > 0 {
		return &duskv1alpha1.ValidateConfigResponse{
			Ok: false, Message: "that configuration is incomplete", FieldErrors: fieldErrors,
		}, nil
	}

	client := s.connect()(settings)
	if _, err := client.Lists(ctx); err != nil {
		return &duskv1alpha1.ValidateConfigResponse{Ok: false, Message: err.Error()}, nil
	}

	curated, err := client.Curated(ctx)
	if err != nil {
		return &duskv1alpha1.ValidateConfigResponse{
			Ok: false, Message: err.Error(),
			FieldErrors: map[string]string{"curated_list": err.Error()},
		}, nil
	}

	return &duskv1alpha1.ValidateConfigResponse{
		Ok: true,
		Message: "reached " + settings.BaseURL + ", curating " +
			strconv.Itoa(len(curated.Bookmarks)) + " bookmarks in " +
			strconv.Itoa(len(curated.Lists)) + " lists under " + curated.Root.Name,
	}, nil
}

// Ingest sends one complete batch and closes, so a call is one whole view the
// host can replace the last one with.
func (s *Server) Ingest(request *duskv1alpha1.IngestRequest, stream duskv1alpha1.PluginService_IngestServer) error {
	settings, fieldErrors := readConfig(request.GetConfig())
	if len(fieldErrors) > 0 {
		return status.Errorf(codes.InvalidArgument, "incomplete configuration: %v", fieldErrors)
	}

	batch, err := s.connect()(settings).Batch(stream.Context())
	if err != nil {
		return status.Error(codes.Unavailable, err.Error())
	}
	return stream.Send(&duskv1alpha1.IngestResponse{Batch: batch})
}

// Settings is this plugin's configuration, read from what Describe declared.
type Settings struct {
	BaseURL         string
	APIKey          string
	Namespace       string
	CuratedList     string
	IncludeArchived bool
}

func readConfig(config *structpb.Struct) (Settings, map[string]string) {
	fields := config.GetFields()
	read := func(name string) string { return strings.TrimSpace(fields[name].GetStringValue()) }

	settings := Settings{
		BaseURL:     strings.TrimSuffix(read("base_url"), "/"),
		APIKey:      read("api_key"),
		Namespace:   read("namespace"),
		CuratedList: read("curated_list"),

		// Dusk renders a bool field as a checkbox and a hand-written config as
		// a string, so both shapes have to mean the same thing.
		IncludeArchived: fields["include_archived"].GetBoolValue() || read("include_archived") == "true",
	}

	problems := map[string]string{}
	if settings.BaseURL == "" {
		problems["base_url"] = "where does Karakeep serve?"
	}
	if settings.APIKey == "" {
		problems["api_key"] = "Karakeep has no anonymous read, so a key is required"
	}
	if len(problems) == 0 {
		return settings, nil
	}
	return settings, problems
}
