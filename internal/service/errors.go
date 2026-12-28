// Package service holds the business rules of connections, profiles and the
// model catalog.
package service

import "github.com/webitel/webitel-go-kit/pkg/errors"

// invalidField is an INVALID_ARGUMENT error about one request field.
func invalidField(id, field, problem string) error {
	return errors.InvalidArgument(field+" "+problem, errors.WithID(id), errors.WithValue("field", field))
}

// requireImmutable rejects a new value of an immutable field; a repeated
// current value is accepted, so a client may send the whole resource back.
func requireImmutable(id, field string, same bool) error {
	if same {
		return nil
	}

	return invalidField(id, field, "is immutable")
}
