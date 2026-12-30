// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package mongo

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/assert/assertbson"
	"go.mongodb.org/mongo-driver/v2/internal/codecutil"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

func TestEnsureID(t *testing.T) {
	t.Parallel()

	oid := bson.NewObjectID()

	testCases := []struct {
		description string
		// TODO: Registry? DecodeOptions?
		doc    bsoncore.Document
		oid    bson.ObjectID
		want   bsoncore.Document
		wantID any
	}{
		{
			description: "missing _id should be first element",
			doc: bsoncore.NewDocumentBuilder().
				AppendString("foo", "bar").
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			want: bsoncore.NewDocumentBuilder().
				AppendObjectID("_id", oid).
				AppendString("foo", "bar").
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			wantID: oid,
		},
		{
			description: "existing ObjectID _id as should remain in place",
			doc: bsoncore.NewDocumentBuilder().
				AppendString("foo", "bar").
				AppendObjectID("_id", oid).
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			want: bsoncore.NewDocumentBuilder().
				AppendString("foo", "bar").
				AppendObjectID("_id", oid).
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			wantID: oid,
		},
		{
			description: "existing float _id as should remain in place",
			doc: bsoncore.NewDocumentBuilder().
				AppendString("foo", "bar").
				AppendDouble("_id", 3.14159).
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			want: bsoncore.NewDocumentBuilder().
				AppendString("foo", "bar").
				AppendDouble("_id", 3.14159).
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			wantID: 3.14159,
		},
		{
			description: "existing float _id as first element should remain first element",
			doc: bsoncore.NewDocumentBuilder().
				AppendDouble("_id", 3.14159).
				AppendString("foo", "bar").
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			want: bsoncore.NewDocumentBuilder().
				AppendDouble("_id", 3.14159).
				AppendString("foo", "bar").
				AppendString("baz", "quix").
				AppendString("hello", "world").
				Build(),
			wantID: 3.14159,
		},
		{
			description: "existing binary _id as first field should not be overwritten",
			doc: bsoncore.NewDocumentBuilder().
				AppendBinary("bin", 0, []byte{0, 0, 0}).
				AppendString("_id", "LongEnoughIdentifier").
				Build(),
			want: bsoncore.NewDocumentBuilder().
				AppendBinary("bin", 0, []byte{0, 0, 0}).
				AppendString("_id", "LongEnoughIdentifier").
				Build(),
			wantID: "LongEnoughIdentifier",
		},
	}

	for _, tc := range testCases {
		tc := tc // Capture range variable.

		t.Run(tc.description, func(t *testing.T) {
			t.Parallel()

			got, gotID, err := ensureID(tc.doc, oid, nil, nil)
			require.NoError(t, err, "ensureID error")

			assert.Equal(t, tc.want, got, "expected and actual documents are different")
			assert.Equal(t, tc.wantID, gotID, "expected and actual IDs are different")

			// Ensure that if the unmarshaled "_id" value is a
			// bson.ObjectID that it is a deep copy and does not share any
			// memory with the document byte slice.
			if oid, ok := gotID.(bson.ObjectID); ok {
				assert.DifferentAddressRanges(t, tc.doc, oid[:])
			}
		})
	}
}

func TestEnsureID_NilObjectID(t *testing.T) {
	t.Parallel()

	doc := bsoncore.NewDocumentBuilder().
		AppendString("foo", "bar").
		Build()

	got, gotIDI, err := ensureID(doc, bson.NilObjectID, nil, nil)
	assert.NoError(t, err)

	gotID, ok := gotIDI.(bson.ObjectID)

	assert.True(t, ok)
	assert.NotEqual(t, bson.NilObjectID, gotID)

	want := bsoncore.NewDocumentBuilder().
		AppendObjectID("_id", gotID).
		AppendString("foo", "bar").
		Build()

	assert.Equal(t, want, got)
}

func TestEnsureIDNoDecode(t *testing.T) {
	t.Parallel()

	oid := bson.NewObjectID()

	t.Run("missing _id prepends ObjectID", func(t *testing.T) {
		t.Parallel()

		doc := bsoncore.NewDocumentBuilder().
			AppendString("foo", "bar").
			Build()
		got := ensureIDNoDecode(doc, oid)
		want := bsoncore.NewDocumentBuilder().
			AppendObjectID("_id", oid).
			AppendString("foo", "bar").
			Build()
		assert.Equal(t, want, got)
	})

	t.Run("existing _id returns document unchanged", func(t *testing.T) {
		t.Parallel()

		doc := bsoncore.NewDocumentBuilder().
			AppendString("foo", "bar").
			AppendInt64("_id", 42).
			Build()
		got := ensureIDNoDecode(doc, oid)
		assert.Equal(t, doc, got)
	})
}

func TestMarshalRawFastPath(t *testing.T) {
	t.Parallel()

	valid := bsoncore.NewDocumentBuilder().
		AppendInt64("_id", 7).
		AppendString("k", "v").
		Build()

	t.Run("valid []byte, bson.Raw, and bsoncore.Document", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			in   any
		}{
			{"[]byte", []byte(valid)},
			{"bson.Raw", bson.Raw(valid)},
			{"bsoncore.Document", valid},
		} {
			got, err := marshalNoCopy(tc.in, nil, nil)
			require.NoError(t, err, tc.name)
			assert.Equal(t, valid, got, tc.name)
		}
	})

	t.Run("trailing bytes after BSON length are trimmed", func(t *testing.T) {
		t.Parallel()

		padded := append(append([]byte(nil), valid...), 0xde, 0xad, 0xbe, 0xef)
		got, err := marshalNoCopy(padded, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, valid, got)
	})

	t.Run("invalid or nil raw BSON returns MarshalError", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			in   any
		}{
			{"nil []byte", []byte(nil)},
			{"empty []byte", []byte{}},
			{"truncated []byte", []byte{10, 0, 0, 0, 0}},
			{"bad terminator", []byte{5, 0, 0, 0, 1}},
			{"element extends past declared length into trailing bytes", []byte{7, 0, 0, 0, 16, 97, 0, 1, 0, 0, 0, 0}},
			{"missing null masked by trailing zero byte", []byte{8, 0, 0, 0, 8, 97, 0, 0, 0}},
			{"nil bson.Raw", bson.Raw(nil)},
		} {
			_, err := marshalNoCopy(tc.in, nil, nil)
			var me MarshalError
			require.ErrorAs(t, err, &me, tc.name)
		}
	})

	t.Run("marshal preserves owned copy for retained callers", func(t *testing.T) {
		t.Parallel()

		input := append([]byte(nil), valid...)
		got, err := marshal(input, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, valid, got)

		// Mutating the caller's slice must not affect the document returned by marshal.
		input[len(input)-2] = 'X'
		assert.Equal(t, valid, got)
	})
}

func TestMarshalAggregatePipeline(t *testing.T) {
	// []byte of [{{"$limit", 12345}}]
	index, arr := bsoncore.AppendArrayStart(nil)
	dindex, arr := bsoncore.AppendDocumentElementStart(arr, "0")
	arr = bsoncore.AppendInt32Element(arr, "$limit", 12345)
	arr, _ = bsoncore.AppendDocumentEnd(arr, dindex)
	arr, _ = bsoncore.AppendArrayEnd(arr, index)

	// []byte of {{"x", 1}}
	index, doc := bsoncore.AppendDocumentStart(nil)
	doc = bsoncore.AppendInt32Element(doc, "x", 1)
	doc, _ = bsoncore.AppendDocumentEnd(doc, index)

	// bsoncore.Array of [{{"$merge", {}}}]
	mergeStage := bsoncore.NewDocumentBuilder().
		StartDocument("$merge").
		FinishDocument().
		Build()
	arrMergeStage := bsoncore.NewArrayBuilder().AppendDocument(mergeStage).Build()

	fooStage := bsoncore.NewDocumentBuilder().AppendString("foo", "bar").Build()
	bazStage := bsoncore.NewDocumentBuilder().AppendString("baz", "qux").Build()
	outStage := bsoncore.NewDocumentBuilder().AppendString("$out", "myColl").Build()

	// bsoncore.Array of [{{"foo", "bar"}}, {{"baz", "qux"}}, {{"$out", "myColl"}}]
	arrOutStage := bsoncore.NewArrayBuilder().
		AppendDocument(fooStage).
		AppendDocument(bazStage).
		AppendDocument(outStage).
		Build()

	// bsoncore.Array of [{{"foo", "bar"}}, {{"$out", "myColl"}}, {{"baz", "qux"}}]
	arrMiddleOutStage := bsoncore.NewArrayBuilder().
		AppendDocument(fooStage).
		AppendDocument(outStage).
		AppendDocument(bazStage).
		Build()

	testCases := []struct {
		name           string
		pipeline       any
		arr            bson.A
		hasOutputStage bool
		err            error
	}{
		{
			"Pipeline/error",
			Pipeline{{{"hello", func() {}}}},
			nil,
			false,
			MarshalError{Value: bson.D{}, Err: errors.New("no encoder found for func()")},
		},
		{
			"Pipeline/success",
			Pipeline{{{"hello", "world"}}, {{"pi", 3.14159}}},
			bson.A{
				bson.D{{"hello", "world"}},
				bson.D{{"pi", 3.14159}},
			},
			false,
			nil,
		},
		{
			"bson.A",
			bson.A{
				bson.D{{"$limit", 12345}},
			},
			bson.A{
				bson.D{{"$limit", 12345}},
			},
			false,
			nil,
		},
		{
			"[]bson.D",
			[]bson.D{{{"$limit", 12345}}},
			bson.A{
				bson.D{{"$limit", 12345}},
			},
			false,
			nil,
		},
		{
			"bson.A/error",
			bson.A{"5"},
			nil,
			false,
			MarshalError{Value: "", Err: errors.New("WriteString can only write while positioned on a Element or Value but is positioned on a TopLevel")},
		},
		{
			"bson.A/success",
			bson.A{bson.D{{"$limit", int32(12345)}}, map[string]any{"$count": "foobar"}},
			bson.A{
				bson.D{{"$limit", int(12345)}},
				bson.D{{"$count", "foobar"}},
			},
			false,
			nil,
		},
		{
			"bson.A/error",
			bson.A{"5"},
			nil,
			false,
			MarshalError{Value: "", Err: errors.New("WriteString can only write while positioned on a Element or Value but is positioned on a TopLevel")},
		},
		{
			"bson.A/success",
			bson.A{bson.D{{"$limit", int32(12345)}}, map[string]any{"$count": "foobar"}},
			bson.A{
				bson.D{{"$limit", int32(12345)}},
				bson.D{{"$count", "foobar"}},
			},
			false,
			nil,
		},
		{
			"[]any/error",
			[]any{"5"},
			nil,
			false,
			MarshalError{Value: "", Err: errors.New("WriteString can only write while positioned on a Element or Value but is positioned on a TopLevel")},
		},
		{
			"[]any/success",
			[]any{bson.D{{"$limit", int32(12345)}}, map[string]any{"$count": "foobar"}},
			bson.A{
				bson.D{{"$limit", int32(12345)}},
				bson.D{{"$count", "foobar"}},
			},
			false,
			nil,
		},
		{
			"bson.ValueMarshaler/MarshalBSONValue error",
			bvMarsh{err: errors.New("MarshalBSONValue error")},
			nil,
			false,
			errors.New("MarshalBSONValue error"),
		},
		{
			"bson.ValueMarshaler/not array",
			bvMarsh{t: bson.TypeString},
			nil,
			false,
			fmt.Errorf("ValueMarshaler returned a %v, but was expecting %v", bson.TypeString, bson.TypeArray),
		},
		{
			"bson.ValueMarshaler/UnmarshalBSONValue error",
			bvMarsh{err: errors.New("UnmarshalBSONValue error")},
			nil,
			false,
			errors.New("UnmarshalBSONValue error"),
		},
		{
			"bson.ValueMarshaler/success",
			bvMarsh{t: bson.TypeArray, data: arr},
			bson.A{
				bson.D{{"$limit", int32(12345)}},
			},
			false,
			nil,
		},
		{
			"bson.ValueMarshaler/success nil",
			bvMarsh{t: bson.TypeArray},
			nil,
			false,
			nil,
		},
		{
			"nil",
			nil,
			nil,
			false,
			errors.New("can only marshal slices and arrays into aggregation pipelines, but got invalid"),
		},
		{
			"not array or slice",
			int64(42),
			nil,
			false,
			errors.New("can only marshal slices and arrays into aggregation pipelines, but got int64"),
		},
		{
			"array/error",
			[1]any{int64(42)},
			nil,
			false,
			MarshalError{Value: int64(0), Err: errors.New("WriteInt64 can only write while positioned on a Element or Value but is positioned on a TopLevel")},
		},
		{
			"array/success",
			[1]any{bson.D{{"$limit", int64(12345)}}},
			bson.A{
				bson.D{{"$limit", int64(12345)}},
			},
			false,
			nil,
		},
		{
			"slice/error",
			[]any{int64(42)},
			nil,
			false,
			MarshalError{Value: int64(0), Err: errors.New("WriteInt64 can only write while positioned on a Element or Value but is positioned on a TopLevel")},
		},
		{
			"slice/success",
			[]any{bson.D{{"$limit", int64(12345)}}},
			bson.A{
				bson.D{{"$limit", int64(12345)}},
			},
			false,
			nil,
		},
		{
			"hasOutputStage/out",
			bson.A{
				bson.D{{"$out", bson.D{
					{"db", "output-db"},
					{"coll", "output-collection"},
				}}},
			},
			bson.A{
				bson.D{{"$out", bson.D{
					{"db", "output-db"},
					{"coll", "output-collection"},
				}}},
			},
			true,
			nil,
		},
		{
			"hasOutputStage/merge",
			bson.A{
				bson.D{{"$merge", bson.D{
					{"into", bson.D{
						{"db", "output-db"},
						{"coll", "output-collection"},
					}},
				}}},
			},
			bson.A{
				bson.D{{"$merge", bson.D{
					{"into", bson.D{
						{"db", "output-db"},
						{"coll", "output-collection"},
					}},
				}}},
			},
			true,
			nil,
		},
		{
			"semantic single document/bson.D",
			bson.D{{"x", 1}},
			nil,
			false,
			errors.New("bson.D is not an allowed pipeline type as it represents a single document. Use bson.A or mongo.Pipeline instead"),
		},
		{
			"semantic single document/bson.Raw",
			bson.Raw(doc),
			nil,
			false,
			errors.New("bson.Raw is not an allowed pipeline type as it represents a single document. Use bson.A or mongo.Pipeline instead"),
		},
		{
			"semantic single document/bsoncore.Document",
			bsoncore.Document(doc),
			nil,
			false,
			errors.New("bsoncore.Document is not an allowed pipeline type as it represents a single document. Use bson.A or mongo.Pipeline instead"),
		},
		{
			"semantic single document/empty bson.D",
			bson.D{},
			bson.A{},
			false,
			nil,
		},
		{
			"semantic single document/empty bson.Raw",
			bson.Raw{},
			bson.A{},
			false,
			nil,
		},
		{
			"semantic single document/empty bsoncore.Document",
			bsoncore.Document{},
			bson.A{},
			false,
			nil,
		},
		{
			"bsoncore.Array/success",
			bsoncore.Array(arr),
			bson.A{
				bson.D{{"$limit", int32(12345)}},
			},
			false,
			nil,
		},
		{
			"bsoncore.Array/mergeStage",
			arrMergeStage,
			bson.A{
				bson.D{{"$merge", bson.D{}}},
			},
			true,
			nil,
		},
		{
			"bsoncore.Array/outStage",
			arrOutStage,
			bson.A{
				bson.D{{"foo", "bar"}},
				bson.D{{"baz", "qux"}},
				bson.D{{"$out", "myColl"}},
			},
			true,
			nil,
		},
		{
			"bsoncore.Array/middleOutStage",
			arrMiddleOutStage,
			bson.A{
				bson.D{{"foo", "bar"}},
				bson.D{{"$out", "myColl"}},
				bson.D{{"baz", "qux"}},
			},
			false,
			nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			arr, hasOutputStage, err := marshalAggregatePipeline(tc.pipeline, nil, nil)
			assert.Equal(t, tc.hasOutputStage, hasOutputStage, "expected hasOutputStage %v, got %v",
				tc.hasOutputStage, hasOutputStage)
			if tc.err != nil {
				assert.NotNil(t, err)
				assert.EqualError(t, err, tc.err.Error())
			} else {
				assert.Nil(t, err)
			}

			var expected bsoncore.Document
			if tc.arr != nil {
				_, expectedBSON, err := bson.MarshalValue(tc.arr)
				assert.Nil(t, err, "MarshalValue error: %v", err)
				expected = bsoncore.Document(expectedBSON)
			}
			assert.Equal(t, expected, arr, "expected array %v, got %v", expected, arr)
		})
	}
}

func TestMarshalValue(t *testing.T) {
	t.Parallel()

	valueMarshaler := bvMarsh{
		t:    bson.TypeString,
		data: bsoncore.AppendString(nil, "foo"),
	}

	testCases := []struct {
		name     string
		value    any
		bsonOpts *options.BSONOptions
		registry *bson.Registry
		want     bsoncore.Value
		wantErr  error
	}{
		{
			name:    "nil document",
			value:   nil,
			wantErr: codecutil.ErrNilValue,
		},
		{
			name:  "value marshaler",
			value: valueMarshaler,
			want: bsoncore.Value{
				Type: bsoncore.Type(valueMarshaler.t),
				Data: valueMarshaler.data,
			},
		},
		{
			name:  "document",
			value: bson.D{{Key: "x", Value: int64(1)}},
			want: bsoncore.Value{
				Type: bsoncore.TypeEmbeddedDocument,
				Data: bsoncore.NewDocumentBuilder().
					AppendInt64("x", 1).
					Build(),
			},
		},
		{
			name: "custom encode options",
			value: struct {
				Int         int64
				NilBytes    []byte
				NilMap      map[string]any
				NilStrings  []string
				ZeroStruct  struct{ X int } `bson:"_,omitempty"`
				StringerMap map[*bson.RawValue]bool
				BSONField   string `json:"jsonField"`
			}{
				Int:         1,
				NilBytes:    nil,
				NilMap:      nil,
				NilStrings:  nil,
				StringerMap: map[*bson.RawValue]bool{{}: true},
			},
			bsonOpts: &options.BSONOptions{
				IntMinSize:              true,
				NilByteSliceAsEmpty:     true,
				NilMapAsEmpty:           true,
				NilSliceAsEmpty:         true,
				OmitZeroStruct:          true,
				StringifyMapKeysWithFmt: true,
				UseJSONStructTags:       true,
			},
			want: bsoncore.Value{
				Type: bsoncore.TypeEmbeddedDocument,
				Data: bsoncore.NewDocumentBuilder().
					AppendInt32("int", 1).
					AppendBinary("nilbytes", 0, []byte{}).
					AppendDocument("nilmap", bsoncore.NewDocumentBuilder().Build()).
					AppendArray("nilstrings", bsoncore.NewArrayBuilder().Build()).
					AppendDocument("stringermap", bsoncore.NewDocumentBuilder().
						AppendBoolean("", true).
						Build()).
					AppendString("jsonField", "").
					Build(),
			},
		},
	}
	for _, tc := range testCases {
		tc := tc // Capture range variable.

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := marshalValue(tc.value, tc.bsonOpts, tc.registry)
			assertbson.EqualValue(t, tc.want, got)
			assert.Equal(t, tc.wantErr, err, "expected and actual error do not match")
		})
	}
}

func TestGetEncoder(t *testing.T) {
	t.Parallel()

	encT := reflect.TypeOf((*bson.Encoder)(nil))
	ctxT := reflect.TypeOf(bson.EncodeContext{})
	for i := 0; i < encT.NumMethod(); i++ {
		m := encT.Method(i)
		// Test methods with no input/output parameter.
		if m.Type.NumIn() != 1 || m.Type.NumOut() != 0 {
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			var opts options.BSONOptions
			optsV := reflect.ValueOf(&opts).Elem()
			f, ok := optsV.Type().FieldByName(m.Name)
			require.True(t, ok, "expected %s field in %s", m.Name, optsV.Type())

			wantEnc := reflect.ValueOf(bson.NewEncoder(nil))
			_ = wantEnc.Method(i).Call(nil)
			wantCtx := wantEnc.Elem().Field(0)
			require.Equal(t, ctxT, wantCtx.Type())

			optsV.FieldByIndex(f.Index).SetBool(true)
			gotEnc := getEncoder(nil, &opts, nil)
			gotCtx := reflect.ValueOf(gotEnc).Elem().Field(0)
			require.Equal(t, ctxT, gotCtx.Type())

			assert.True(t, gotCtx.Equal(wantCtx), "expected %v: %v, got: %v", ctxT, wantCtx, gotCtx)
		})
	}
}

var _ bson.ValueMarshaler = bvMarsh{}

type bvMarsh struct {
	t    bson.Type
	data []byte
	err  error
}

func (b bvMarsh) MarshalBSONValue() (byte, []byte, error) {
	return byte(b.t), b.data, b.err
}

func TestAppendAdditionalCmd(t *testing.T) {
	t.Run("append to an empty dst", func(t *testing.T) {
		additionalCmd := bson.D{{Key: "a", Value: int32(1)}}

		got, err := appendAdditionalCmd(nil, additionalCmd)
		require.NoError(t, err, "appendAdditionalCmd error")

		raw, err := bson.Marshal(additionalCmd)
		require.NoError(t, err, "Marshal error")
		want := raw[4 : len(raw)-1]
		require.Equal(t, want, got, "expected the element bytes for %v", additionalCmd)
	})

	t.Run("append empty", func(t *testing.T) {
		dst := bsoncore.AppendStringElement(nil, "find", "coll")

		var got []byte
		var err error

		got, err = appendAdditionalCmd(dst, nil)
		require.NoError(t, err, "appendAdditionalCmd error")
		require.Equal(t, dst, got, "expected dst to be returned unchanged")

		got, err = appendAdditionalCmd(dst, bson.D{})
		require.NoError(t, err, "appendAdditionalCmd error")
		require.Equal(t, dst, got, "expected dst to be returned unchanged")
	})

	splice := func(t *testing.T, prefix, additionalCmd bson.D) (bson.Raw, error) {
		t.Helper()

		idx, dst := bsoncore.AppendDocumentStart(nil)
		raw, err := bson.Marshal(prefix)
		require.NoError(t, err, "Marshal error")
		dst = append(dst, raw[4:len(raw)-1]...)

		dst, err = appendAdditionalCmd(dst, additionalCmd)
		if err != nil {
			return nil, err
		}

		dst, err = bsoncore.AppendDocumentEnd(dst, idx)
		require.NoError(t, err, "AppendDocumentEnd error")

		return bson.Raw(dst), nil
	}

	keys := func(t *testing.T, doc bson.Raw) []string {
		t.Helper()

		elems, err := doc.Elements()
		require.NoError(t, err, "Elements error")

		out := make([]string, 0, len(elems))
		for _, elem := range elems {
			out = append(out, elem.Key())
		}

		return out
	}

	t.Run("splices onto existing elements", func(t *testing.T) {
		got, err := splice(t, bson.D{{Key: "find", Value: "coll"}}, bson.D{
			{Key: "b", Value: int32(1)},
			{Key: "a", Value: int32(2)},
			{Key: "a", Value: int32(3)}, // duplicate key, should be preserved
			{Key: "d", Value: int32(4)},
			{Key: "c", Value: int32(5)},
		})
		require.NoError(t, err, "appendAdditionalCmd error")

		// appendAdditionalCmd should preserve order and duplicates.
		want := []string{"find", "b", "a", "a", "d", "c"}
		gotKeys := keys(t, got)
		require.Equal(t, want, gotKeys, "expected command fields %v, got %v", want, gotKeys)

		for key, want := range map[string]int32{
			"b": 1,
			"a": 2, // appendAdditionalCmd should not overwrite existing keys
			"d": 4,
			"c": 5,
		} {
			val, ok := got.Lookup(key).Int32OK()
			require.True(t, ok, "expected %v to be an int32", key)
			require.Equal(t, want, val, "expected %v %v, got %v", key, want, val)
		}
	})
}
