// Package grpc serves the ai/v1 contracts.
package grpc

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/store"
	"github.com/webitel/webitel-ai-hub/internal/store/query"
)

const defaultPageSize = 20

type pageRequest interface {
	GetPage() int32
	GetSize() int32
	GetSort() string
}

func pageFromProto(req pageRequest) store.Page {
	page := store.Page{Number: int(req.GetPage()), Size: int(req.GetSize()), Sort: req.GetSort()}
	if page.Number == 0 {
		page.Number = 1
	}

	if page.Size == 0 {
		page.Size = defaultPageSize
	}

	return page
}

// projection is the set of resource fields a response contains.
type projection []string

// newProjection reads the fields parameter of a request for the resource;
// an empty one means the default fields.
func newProjection(resource proto.Message, requested []string, defaults projection) (projection, error) {
	fields := resource.ProtoReflect().Descriptor().Fields()

	allow := make(map[string]struct{}, fields.Len())
	for i := range fields.Len() {
		allow[string(fields.Get(i).Name())] = struct{}{}
	}

	selected, err := query.SelectFields(requested, allow, []string{"id"})
	if err != nil {
		return nil, err
	}

	if len(selected) == 0 {
		return defaults, nil
	}

	return selected, nil
}

// apply clears the fields outside the projection.
func (p projection) apply(resource proto.Message) {
	message := resource.ProtoReflect()
	fields := message.Descriptor().Fields()

	for i := range fields.Len() {
		if field := fields.Get(i); !slices.Contains(p, string(field.Name())) {
			message.Clear(field)
		}
	}
}

// updateMask reduces the paths of x_json_mask to the contract names of the
// resource fields. A nested path selects its whole root field. Output only
// fields are ignored, unknown ones are rejected.
func updateMask(resource proto.Message, paths, outputOnly []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.InvalidArgument("the update names no fields", errors.WithID("ai_hub.update.mask_required"))
	}

	fields := resource.ProtoReflect().Descriptor().Fields()

	mask := make([]string, 0, len(paths))

	for _, path := range paths {
		root, _, _ := strings.Cut(path, ".")

		field := fields.ByName(protoreflect.Name(root))
		if field == nil {
			field = fields.ByJSONName(root)
		}

		if field == nil {
			return nil, errors.InvalidArgument("the update has an unknown field: "+root,
				errors.WithID("ai_hub.update.field_unknown"), errors.WithValue("field", root))
		}

		name := string(field.Name())
		if !slices.Contains(outputOnly, name) && !slices.Contains(mask, name) {
			mask = append(mask, name)
		}
	}

	return mask, nil
}
