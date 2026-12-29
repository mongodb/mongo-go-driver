// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package driverutil

import (
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/mongo/address"
)

// helloResponse returns a minimal well-formed hello response with the given
// fields appended.
func helloResponse(t *testing.T, extra ...bson.E) bson.Raw {
	t.Helper()

	doc := bson.D{
		{"ok", 1},
		{"isWritablePrimary", true},
		{"minWireVersion", int32(MinWireVersion)},
		{"maxWireVersion", int32(MaxWireVersion)},
	}
	doc = append(doc, extra...)

	raw, err := bson.Marshal(doc)
	require.NoError(t, err)

	return raw
}

func TestNewServerDescription_NumericRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		field bson.E
	}{
		{"negative maxBsonObjectSize", bson.E{"maxBsonObjectSize", int64(-1)}},
		{"negative maxMessageSizeBytes", bson.E{"maxMessageSizeBytes", int64(-1)}},
		{"negative maxWriteBatchSize", bson.E{"maxWriteBatchSize", int64(-1)}},
		{"negative setVersion", bson.E{"setVersion", int64(-1)}},
		{"maxBsonObjectSize past uint32", bson.E{"maxBsonObjectSize", int64(math.MaxUint32) + 1}},
		{"maxMessageSizeBytes past uint32", bson.E{"maxMessageSizeBytes", int64(math.MaxUint32) + 1}},
		{"maxWriteBatchSize past uint32", bson.E{"maxWriteBatchSize", int64(math.MaxUint32) + 1}},
		{"setVersion past uint32", bson.E{"setVersion", int64(math.MaxUint32) + 1}},
		{"maxMessageSizeBytes as out of range double", bson.E{"maxMessageSizeBytes", -1.0}},
		{"maxWireVersion past int32", bson.E{"maxWireVersion", int64(math.MaxInt32) + 1}},
		{"minWireVersion before int32", bson.E{"minWireVersion", int64(math.MinInt32) - 1}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			desc := NewServerDescription(address.Address("localhost:27017"),
				helloResponse(t, test.field))

			assert.Error(t, desc.LastError, "expected an error for %q", test.field.Key)
			assert.Equal(t, uint32(0), desc.MaxDocumentSize, "MaxDocumentSize")
			assert.Equal(t, uint32(0), desc.MaxMessageSize, "MaxMessageSize")
			assert.Equal(t, uint32(0), desc.MaxBatchCount, "MaxBatchCount")
			assert.Equal(t, uint32(0), desc.SetVersion, "SetVersion")
		})
	}
}

func TestNewServerDescription_NumericLimits(t *testing.T) {
	t.Parallel()

	desc := NewServerDescription(address.Address("localhost:27017"), helloResponse(t,
		bson.E{"maxBsonObjectSize", int32(16777216)},
		bson.E{"maxMessageSizeBytes", int32(48000000)},
		bson.E{"maxWriteBatchSize", int32(100000)},
		bson.E{"setVersion", int64(math.MaxUint32)},
	))

	assert.NoError(t, desc.LastError)
	assert.Equal(t, uint32(16777216), desc.MaxDocumentSize, "MaxDocumentSize")
	assert.Equal(t, uint32(48000000), desc.MaxMessageSize, "MaxMessageSize")
	assert.Equal(t, uint32(100000), desc.MaxBatchCount, "MaxBatchCount")
	assert.Equal(t, uint32(math.MaxUint32), desc.SetVersion, "SetVersion")
	assert.Equal(t, int32(MinWireVersion), desc.WireVersion.Min, "WireVersion.Min")
	assert.Equal(t, int32(MaxWireVersion), desc.WireVersion.Max, "WireVersion.Max")
}
