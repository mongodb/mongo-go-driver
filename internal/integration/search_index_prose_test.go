// Copyright (C) MongoDB, Inc. 2023-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package integration

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/integration/mtest"
	"go.mongodb.org/mongo-driver/v2/internal/mongoutil"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/internal/uuid"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readconcern"
	"go.mongodb.org/mongo-driver/v2/mongo/writeconcern"
)

func TestSearchIndexProse(t *testing.T) {
	t.Parallel()

	const timeout = 5 * time.Minute

	uri := os.Getenv("SEARCH_INDEX_URI")
	if uri == "" {
		t.Skip("skipping")
	}

	opts := options.Client().ApplyURI(uri).SetTimeout(timeout)
	mt := mtest.New(t, mtest.NewOptions().ClientOptions(opts).MinServerVersion("7.0").Topologies(mtest.ReplicaSet))

	mt.Run("case 1: Driver can successfully create and list search indexes", func(mt *mtest.T) {
		ctx := context.Background()

		_, err := mt.Coll.InsertOne(ctx, bson.D{})
		require.NoError(mt, err, "failed to insert")

		view := mt.Coll.SearchIndexes()

		definition := bson.D{{"mappings", bson.D{{"dynamic", false}}}}
		searchName := "test-search-index"
		opts := options.SearchIndexes().SetName(searchName)
		index, err := view.CreateOne(ctx, mongo.SearchIndexModel{
			Definition: definition,
			Options:    opts,
		})
		require.NoError(mt, err, "failed to create index")
		require.Equal(mt, searchName, index, "unmatched name")

		awaitCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		doc, err := awaitSearchIndex(awaitCtx, mt, view, searchName, searchIndexQueryable())
		require.NoError(mt, err, "failed to list")

		actual := requireSearchIndexBool(mt, doc, "latestDefinition", "mappings", "dynamic")
		assert.False(mt, actual, "expected latestDefinition.mappings.dynamic to be false")
	})

	mt.Run("case 2: Driver can successfully create multiple indexes in batch", func(mt *mtest.T) {
		ctx := context.Background()

		_, err := mt.Coll.InsertOne(ctx, bson.D{})
		require.NoError(mt, err, "failed to insert")

		view := mt.Coll.SearchIndexes()

		definition := bson.D{{"mappings", bson.D{{"dynamic", false}}}}
		models := []mongo.SearchIndexModel{
			{
				Definition: definition,
				Options:    options.SearchIndexes().SetName("test-search-index-1"),
			},
			{
				Definition: definition,
				Options:    options.SearchIndexes().SetName("test-search-index-2"),
			},
		}
		indexes, err := view.CreateMany(ctx, models)
		require.NoError(mt, err, "failed to create index")
		require.Equal(mt, 2, len(indexes), "expected 2 indexes")
		for _, model := range models {
			args, err := mongoutil.NewOptions[options.SearchIndexesOptions](model.Options)
			require.NoError(mt, err, "failed to construct options from builder")

			require.Contains(mt, indexes, *args.Name)
		}

		for _, model := range models {
			args, err := mongoutil.NewOptions[options.SearchIndexesOptions](model.Options)
			require.NoError(mt, err, "failed to construct options from builder")

			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			doc, err := awaitSearchIndex(ctx, mt, view, *args.Name, searchIndexQueryable())
			cancel()
			require.NoError(mt, err, "failed to list")

			assert.Equal(mt, *args.Name, requireSearchIndexString(mt, doc, "name"), "unmatched name")

			actual := requireSearchIndexBool(mt, doc, "latestDefinition", "mappings", "dynamic")
			assert.False(mt, actual, "expected latestDefinition.mappings.dynamic to be false")
		}
	})

	mt.Run("case 3: Driver can successfully drop search indexes", func(mt *mtest.T) {
		ctx := context.Background()

		_, err := mt.Coll.InsertOne(ctx, bson.D{})
		require.NoError(mt, err, "failed to insert")

		view := mt.Coll.SearchIndexes()

		definition := bson.D{{"mappings", bson.D{{"dynamic", false}}}}
		searchName := "test-search-index"
		opts := options.SearchIndexes().SetName(searchName)
		index, err := view.CreateOne(ctx, mongo.SearchIndexModel{
			Definition: definition,
			Options:    opts,
		})
		require.NoError(mt, err, "failed to create index")
		require.Equal(mt, searchName, index, "unmatched name")

		createOneCtx, createOneCancel := context.WithTimeout(context.Background(), timeout)
		defer createOneCancel()

		_, err = awaitSearchIndex(createOneCtx, mt, view, searchName, searchIndexQueryable())
		require.NoError(mt, err, "failed to list")

		err = view.DropOne(ctx, searchName)
		require.NoError(mt, err, "failed to drop index")

		dropOneCtx, dropOneCancel := context.WithTimeout(context.Background(), timeout)
		defer dropOneCancel()

		_, err = awaitSearchIndex(dropOneCtx, mt, view, searchName, searchIndexDropped())
		require.NoError(mt, err, "failed to list")
	})

	mt.Run("case 4: Driver can update a search index", func(mt *mtest.T) {
		ctx := context.Background()

		_, err := mt.Coll.InsertOne(ctx, bson.D{})
		require.NoError(mt, err, "failed to insert")

		view := mt.Coll.SearchIndexes()

		definition := bson.D{{"mappings", bson.D{{"dynamic", false}}}}
		searchName := "test-search-index"
		opts := options.SearchIndexes().SetName(searchName)
		index, err := view.CreateOne(ctx, mongo.SearchIndexModel{
			Definition: definition,
			Options:    opts,
		})
		require.NoError(mt, err, "failed to create index")
		require.Equal(mt, searchName, index, "unmatched name")

		createOneCtx, createOneCancel := context.WithTimeout(context.Background(), timeout)
		defer createOneCancel()

		_, err = awaitSearchIndex(createOneCtx, mt, view, searchName, searchIndexQueryable())
		require.NoError(mt, err, "failed to list")

		definition = bson.D{{"mappings", bson.D{{"dynamic", true}}}}
		err = view.UpdateOne(ctx, searchName, definition)
		require.NoError(mt, err, "failed to update index")

		updateOneCtx, updateOneCancel := context.WithTimeout(context.Background(), timeout)
		defer updateOneCancel()

		doc, err := awaitSearchIndex(updateOneCtx, mt, view, searchName,
			searchIndexQueryableWithStatus("READY"))
		require.NoError(mt, err, "failed to list")
		require.True(mt, requireSearchIndexBool(mt, doc, "latestDefinition", "mappings", "dynamic"),
			"expected latestDefinition.mappings.dynamic to be true")
	})

	mt.Run("case 5: dropSearchIndex suppresses namespace not found errors", func(mt *mtest.T) {
		ctx := context.Background()

		id, err := uuid.New()
		require.NoError(mt, err)

		collection := mt.CreateCollection(mtest.Collection{
			Name: id.String(),
		}, false)

		err = collection.SearchIndexes().DropOne(ctx, "foo")
		require.NoError(mt, err)
	})

	mt.RunOpts("case 6: Driver can successfully create and list search indexes with non-default readConcern and writeConcern",
		mtest.NewOptions().CollectionOptions(options.Collection().SetWriteConcern(writeconcern.W1()).SetReadConcern(readconcern.Majority())),
		func(mt *mtest.T) {
			ctx := context.Background()

			_, err := mt.Coll.InsertOne(ctx, bson.D{})
			require.NoError(mt, err, "failed to insert")

			view := mt.Coll.SearchIndexes()

			definition := bson.D{{"mappings", bson.D{{"dynamic", false}}}}
			const searchName = "test-search-index-case6"
			opts := options.SearchIndexes().SetName(searchName)
			index, err := view.CreateOne(ctx, mongo.SearchIndexModel{
				Definition: definition,
				Options:    opts,
			})
			require.NoError(mt, err, "failed to create index")
			require.Equal(mt, searchName, index, "unmatched name")
			awaitCtx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()

			doc, err := awaitSearchIndex(awaitCtx, mt, view, searchName, searchIndexQueryable())
			require.NoError(mt, err, "failed to list")

			actual := requireSearchIndexBool(mt, doc, "latestDefinition", "mappings", "dynamic")
			assert.False(mt, actual, "expected latestDefinition.mappings.dynamic to be false")
		})

	case7CollName, err := uuid.New()
	assert.NoError(mt, err, "failed to create random collection name for case #7")

	mt.RunOpts("case 7: Driver can successfully handle search index types when creating indexes",
		mtest.NewOptions().CollectionName(case7CollName.String()),
		func(mt *mtest.T) {
			ctx := context.Background()

			_, err := mt.Coll.InsertOne(ctx, bson.D{})
			require.NoError(mt, err, "failed to insert")

			view := mt.Coll.SearchIndexes()

			definition := bson.D{{"mappings", bson.D{{"dynamic", false}}}}
			indexName := "test-search-index-case7-implicit"
			opts := options.SearchIndexes().SetName(indexName)
			index, err := view.CreateOne(ctx, mongo.SearchIndexModel{
				Definition: definition,
				Options:    opts,
			})
			require.NoError(mt, err, "failed to create index")
			require.Equal(mt, indexName, index, "unmatched name")
			implicitCtx, implicitCancel := context.WithTimeout(context.Background(), timeout)
			defer implicitCancel()

			doc, err := awaitSearchIndex(implicitCtx, mt, view, indexName, searchIndexQueryable())
			require.NoError(mt, err, "failed to list")
			assert.Equal(mt, "search", requireSearchIndexString(mt, doc, "type"))

			indexName = "test-search-index-case7-explicit"
			opts = options.SearchIndexes().SetName(indexName).SetType("search")
			index, err = view.CreateOne(ctx, mongo.SearchIndexModel{
				Definition: definition,
				Options:    opts,
			})
			require.NoError(mt, err, "failed to create index")
			require.Equal(mt, indexName, index, "unmatched name")

			explicitCtx, explicitCancel := context.WithTimeout(context.Background(), timeout)
			defer explicitCancel()

			doc, err = awaitSearchIndex(explicitCtx, mt, view, indexName, searchIndexQueryable())
			require.NoError(mt, err, "failed to list")
			assert.Equal(mt, "search", requireSearchIndexString(mt, doc, "type"))

			indexName = "test-search-index-case7-vector"
			type vectorDefinitionField struct {
				Type          string `bson:"type"`
				Path          string `bson:"path"`
				NumDimensions int    `bson:"numDimensions"`
				Similarity    string `bson:"similarity"`
			}

			type vectorDefinition struct {
				Fields []vectorDefinitionField `bson:"fields"`
			}

			opts = options.SearchIndexes().SetName(indexName).SetType("vectorSearch")
			index, err = view.CreateOne(ctx, mongo.SearchIndexModel{
				Definition: vectorDefinition{
					Fields: []vectorDefinitionField{{"vector", "path", 1536, "euclidean"}},
				},
				Options: opts,
			})
			require.NoError(mt, err, "failed to create index")
			require.Equal(mt, indexName, index, "unmatched name")
			vectorCtx, vectorCancel := context.WithTimeout(context.Background(), timeout)
			defer vectorCancel()

			doc, err = awaitSearchIndex(vectorCtx, mt, view, indexName, searchIndexQueryable())
			require.NoError(mt, err, "failed to list")
			assert.Equal(mt, "vectorSearch", requireSearchIndexString(mt, doc, "type"))
		})

	case8CollName, err := uuid.New()
	assert.NoError(mt, err, "failed to create random collection name for case #8")

	mt.RunOpts("case 8: Driver requires explicit type to create a vector search index",
		mtest.NewOptions().CollectionName(case8CollName.String()),
		func(mt *mtest.T) {
			ctx := context.Background()

			_, err := mt.Coll.InsertOne(ctx, bson.D{})
			require.NoError(mt, err, "failed to insert")

			view := mt.Coll.SearchIndexes()

			type vectorDefinitionField struct {
				Type          string `bson:"type"`
				Path          string `bson:"path"`
				NumDimensions int    `bson:"numDimensions"`
				Similarity    string `bson:"similarity"`
			}

			type vectorDefinition struct {
				Fields []vectorDefinitionField `bson:"fields"`
			}

			const indexName = "test-search-index-case7-vector"
			opts := options.SearchIndexes().SetName(indexName)
			_, err = view.CreateOne(ctx, mongo.SearchIndexModel{
				Definition: vectorDefinition{
					Fields: []vectorDefinitionField{{"vector", "plot_embedding", 1536, "euclidean"}},
				},
				Options: opts,
			})
			assert.ErrorContains(mt, err, "Attribute mappings missing")
		})

	mt.Run("case 9: Drivers use server default for unspecified name (`default`) and type (`search`)", func(mt *mtest.T) {
		cases := []struct {
			name string
			opts *options.SearchIndexesOptionsBuilder
		}{
			{name: "empty options", opts: options.SearchIndexes()},
			{name: "nil options", opts: nil},
		}

		for _, tc := range cases {
			mt.Run(tc.name, func(mt *mtest.T) {
				view := mt.Coll.SearchIndexes()
				definition := bson.D{
					{"mappings", bson.D{
						{"dynamic", true},
					}},
				}

				indexName, err := view.CreateOne(context.Background(), mongo.SearchIndexModel{
					Definition: definition,
					Options:    tc.opts,
				})
				require.NoError(mt, err, "failed to create index")
				require.Equal(mt, "default", indexName)

				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()

				doc, err := awaitSearchIndex(ctx, mt, view, indexName, searchIndexQueryable())
				require.NoError(mt, err, "failed to list")
				require.Equal(mt, "search", requireSearchIndexString(mt, doc, "type"))
			})
		}
	})
}

// awaitSearchIndex polls listSearchIndexes for the index named name until match
// accepts the returned indexes or ctx expires. The result is empty once the
// index has been dropped.
func awaitSearchIndex(
	ctx context.Context,
	mt *mtest.T,
	view mongo.SearchIndexView,
	name string,
	match func([]bson.Raw) (bson.Raw, bool),
) (bson.Raw, error) {
	const searchIndexPollInterval = 5 * time.Second

	for {
		cursor, err := view.List(ctx, options.SearchIndexes().SetName(name))
		if err != nil {
			return nil, fmt.Errorf("failed to list search indexes: %w", err)
		}

		var docs []bson.Raw
		if err = cursor.All(ctx, &docs); err != nil {
			return nil, fmt.Errorf("failed to list search indexes: %w", err)
		}

		if doc, ok := match(docs); ok {
			return doc, nil
		}
		mt.Logf("search index %q is not ready (%d returned), sleeping %s...", name, len(docs), searchIndexPollInterval)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("timed out waiting for search index %q: %w", name, ctx.Err())
		case <-time.After(searchIndexPollInterval):
		}
	}
}

// searchIndexQueryable matches once a returned index is queryable.
func searchIndexQueryable() func([]bson.Raw) (bson.Raw, bool) {
	return searchIndexQueryableWithStatus("")
}

// searchIndexQueryableWithStatus is searchIndexQueryable with an additional status
// requirement, which is ignored if status is empty.
func searchIndexQueryableWithStatus(status string) func([]bson.Raw) (bson.Raw, bool) {
	return func(docs []bson.Raw) (bson.Raw, bool) {
		for _, doc := range docs {
			// Use the OK accessors so that a document without these fields, or with
			// unexpected types, is treated as not ready.
			if queryable, ok := doc.Lookup("queryable").BooleanOK(); !ok || !queryable {
				continue
			}
			if status != "" {
				if actual, ok := doc.Lookup("status").StringValueOK(); !ok || actual != status {
					continue
				}
			}

			return doc, true
		}

		return nil, false
	}
}

// searchIndexDropped matches once no index is returned for the awaited name. The
// name is applied by the query's name filter, so an empty result means the index
// is gone.
func searchIndexDropped() func([]bson.Raw) (bson.Raw, bool) {
	return func(docs []bson.Raw) (bson.Raw, bool) {
		return nil, len(docs) == 0
	}
}

// requireSearchIndexString returns the string at path in doc, failing the test
// if it is missing or not a string.
func requireSearchIndexString(mt *mtest.T, doc bson.Raw, path ...string) string {
	mt.Helper()

	val, err := doc.LookupErr(path...)
	require.NoError(mt, err, "failed to look up %v in %s", path, doc)

	str, ok := val.StringValueOK()
	require.True(mt, ok, "expected %v to be a string in %s", path, doc)

	return str
}

// requireSearchIndexBool returns the boolean at path in doc, failing the test
// if it is missing or not a boolean.
func requireSearchIndexBool(mt *mtest.T, doc bson.Raw, path ...string) bool {
	mt.Helper()

	val, err := doc.LookupErr(path...)
	require.NoError(mt, err, "failed to look up %v in %s", path, doc)

	b, ok := val.BooleanOK()
	require.True(mt, ok, "expected %v to be a boolean in %s", path, doc)

	return b
}
