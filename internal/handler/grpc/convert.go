package grpc

import (
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	general "buf.build/gen/go/webitel/general/protocolbuffers/go"

	"github.com/webitel/webitel-go-kit/pkg/errors"
)

// enumNumbers converts contract enum values to the numbers kept in the database.
func enumNumbers[E ~int32](values []E) []int16 {
	numbers := make([]int16, 0, len(values))
	for _, value := range values {
		numbers = append(numbers, enumNumber(value))
	}

	return numbers
}

// enumNumber converts a contract enum value; validation has already limited it
// to the defined ones.
func enumNumber[E ~int32](value E) int16 {
	return int16(value) //nolint:gosec // defined enum numbers fit
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func unixMilli(t time.Time) int64 { return t.UnixMilli() }

func userToProto(id *int64) *general.Lookup {
	if id == nil {
		return nil
	}

	return &general.Lookup{Id: *id}
}

// structToProto converts a JSON object read from the database; nil stays unset.
func structToProto(field string, value map[string]any) (*structpb.Struct, error) {
	var result *structpb.Struct

	if value != nil {
		var err error
		if result, err = structpb.NewStruct(value); err != nil {
			return nil, errors.Internal("failed to read "+field,
				errors.WithID("ai_hub.response.struct_invalid"), errors.WithCause(err))
		}
	}

	return result, nil
}
