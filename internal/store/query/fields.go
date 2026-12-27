package query

import (
	"slices"
	"strings"

	"github.com/webitel/webitel-go-kit/pkg/errors"
)

// SelectFields returns the requested names in request order. A name missing from
// allow is an INVALID_ARGUMENT error.
//
// Callers may pass one field per element or pack several into one element with
// commas or spaces. Names are lowercased and duplicates are dropped. An empty
// request returns nil so the caller can apply its own defaults. When the request
// is not empty, the identity names are appended if they were not already selected.
func SelectFields(requested []string, allow map[string]struct{}, identity []string) ([]string, error) {
	names := normalizeFields(requested)
	if len(names) == 0 {
		return nil, nil
	}

	selected := make([]string, 0, len(names)+len(identity))

	for _, name := range append(names, identity...) {
		if _, ok := allow[name]; !ok {
			return nil, errors.InvalidArgument("fields has an unknown field: "+name,
				errors.WithID("ai_hub.list.field_unknown"), errors.WithValue("field", name))
		}

		if !slices.Contains(selected, name) {
			selected = append(selected, name)
		}
	}

	return selected, nil
}

func normalizeFields(fields []string) []string {
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		for _, name := range strings.FieldsFunc(field, isFieldSeparator) {
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" {
				continue
			}

			out = append(out, name)
		}
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

func isFieldSeparator(r rune) bool {
	return r == ',' || r == ' '
}
