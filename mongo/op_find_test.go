// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package mongo

import (
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/description"
)

func TestFindOpCommandBatchSize(t *testing.T) {
	int32Ptr := func(v int32) *int32 { return &v }
	int64Ptr := func(v int64) *int64 { return &v }

	testCases := []struct {
		name          string
		batchSize     *int32
		limit         *int64
		wantBatchSize *int32
	}{
		{
			name:          "no batchSize",
			limit:         int64Ptr(4),
			wantBatchSize: nil,
		},
		{
			name:          "batchSize without limit",
			batchSize:     int32Ptr(4),
			wantBatchSize: int32Ptr(4),
		},
		{
			name:          "batchSize less than limit",
			batchSize:     int32Ptr(2),
			limit:         int64Ptr(4),
			wantBatchSize: int32Ptr(2),
		},
		{
			name:          "batchSize greater than limit",
			batchSize:     int32Ptr(5),
			limit:         int64Ptr(4),
			wantBatchSize: int32Ptr(5),
		},
		{
			name:          "batchSize equal to limit",
			batchSize:     int32Ptr(4),
			limit:         int64Ptr(4),
			wantBatchSize: int32Ptr(5),
		},
		{
			name:          "batchSize and limit equal to zero",
			batchSize:     int32Ptr(0),
			limit:         int64Ptr(0),
			wantBatchSize: int32Ptr(0),
		},
		{
			name:          "batchSize and limit equal to max int32",
			batchSize:     int32Ptr(math.MaxInt32),
			limit:         int64Ptr(math.MaxInt32),
			wantBatchSize: int32Ptr(math.MaxInt32),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			op := &findOp{
				collection: "coll",
				batchSize:  tc.batchSize,
				limit:      tc.limit,
			}

			idx, dst := bsoncore.AppendDocumentStart(nil)
			dst, err := op.command(dst, description.SelectedServer{})
			require.NoError(t, err)
			dst, err = bsoncore.AppendDocumentEnd(dst, idx)
			require.NoError(t, err)

			val, err := bsoncore.Document(dst).LookupErr("batchSize")
			if tc.wantBatchSize == nil {
				assert.ErrorIs(t, err, bsoncore.ErrElementNotFound)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, *tc.wantBatchSize, val.Int32())
		})
	}
}
