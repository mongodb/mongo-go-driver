// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package mongo

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func BenchmarkCursorSmallDocuments(b *testing.B) {
	type result struct {
		ID       string  `bson:"_id"`
		Key      []any   `bson:"key"`
		Stored   float64 `bson:"stored"`
		DataJSON string  `bson:"data_json"`
	}
	const id = "0000000000000001"
	const stored = 1700000000.1
	raw, err := bson.Marshal(bson.D{{Key: "_id", Value: id}, {Key: "stored", Value: stored}})
	if err != nil {
		b.Fatal(err)
	}
	docs := make([]any, 500)
	for i := range docs {
		docs[i] = bson.Raw(raw)
	}

	b.Run("Decode", func(b *testing.B) {
		cur, err := NewCursorFromDocuments(docs[:1], nil, nil)
		if err != nil {
			b.Fatal(err)
		}
		defer cur.Close(b.Context())
		if !cur.Next(b.Context()) {
			b.Fatal("expected a document")
		}
		b.ReportAllocs()
		for b.Loop() {
			var dst result
			if err := cur.Decode(&dst); err != nil {
				b.Fatal(err)
			}
			if dst.ID != id || dst.Stored != stored {
				b.Fatal("incorrect decoded document")
			}
		}
	})

	b.Run("All", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			cur, err := NewCursorFromDocuments(docs, nil, nil)
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			var dst []result
			if err := cur.All(b.Context(), &dst); err != nil {
				b.Fatal(err)
			}
			if len(dst) != len(docs) {
				b.Fatalf("expected %d documents, got %d", len(docs), len(dst))
			}
			for _, doc := range dst {
				if doc.ID != id || doc.Stored != stored {
					b.Fatal("incorrect decoded document")
				}
			}
		}
	})
}
