// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package mongo

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

// upsertedReply builds an update reply that reports one upsert at index.
func upsertedReply(index int32) bson.D {
	upserted := bson.D{
		{"index", index},
		{"_id", int32(1)},
	}

	return bson.D{
		{"ok", 1},
		{"n", 1},
		{"nModified", 0},
		{"upserted", bson.A{upserted}},
	}
}

// writeErrorReply builds an update reply that reports one write error at index.
func writeErrorReply(index int32) bson.D {
	writeError := bson.D{
		{"index", index},
		{"code", int32(11000)},
		{"errmsg", "duplicate key"},
	}

	return bson.D{
		{"ok", 1},
		{"n", 0},
		{"nModified", 0},
		{"writeErrors", bson.A{writeError}},
	}
}

// TestBulkWrite_replyIndexOutsideBatch asserts that runBatch rejects a reply
// whose "index" does not address one of the writes in the batch. The server
// chooses that value, and it reaches batch.models and batch.indexes directly,
// so an out-of-range value used to panic.
func TestBulkWrite_replyIndexOutsideBatch(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		reply   bson.D
		wantErr string
	}{
		{
			name:    "negative upserted index",
			reply:   upsertedReply(-1),
			wantErr: "upserted document has an 'index' value outside the batch: -1",
		},
		{
			name:    "upserted index past the batch",
			reply:   upsertedReply(7),
			wantErr: "upserted document has an 'index' value outside the batch: 7",
		},
		{
			name:    "negative write error index",
			reply:   writeErrorReply(-1),
			wantErr: "write error has an 'index' value outside the batch: -1",
		},
		{
			name:    "write error index past the batch",
			reply:   writeErrorReply(7),
			wantErr: "write error has an 'index' value outside the batch: 7",
		},
	}

	for _, tc := range testCases {
		tc := tc // Capture range variable.

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client, err := newClient()
			require.NoError(t, err, "newClient error: %v", err)
			client.deployment = drivertest.NewMockDeployment(tc.reply)

			model := NewUpdateOneModel().
				SetFilter(bson.D{{"a", 1}}).
				SetUpdate(bson.D{{"$set", bson.D{{"a", 2}}}}).
				SetUpsert(true)

			coll := client.Database("db").Collection("coll")
			_, err = coll.BulkWrite(context.Background(), []WriteModel{model})
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}
