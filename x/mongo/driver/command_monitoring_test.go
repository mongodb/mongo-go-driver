// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/handshake"
	"go.mongodb.org/mongo-driver/v2/internal/logger"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

func TestCommandMonitoring(t *testing.T) {
	t.Run("redactCommand", func(t *testing.T) {
		emptyDoc := bsoncore.BuildDocumentFromElements(nil)
		legacyHello := bsoncore.BuildDocumentFromElements(nil,
			bsoncore.AppendInt32Element(nil, handshake.LegacyHello, 1),
		)
		legacyHelloLowercase := bsoncore.BuildDocumentFromElements(nil,
			bsoncore.AppendInt32Element(nil, handshake.LegacyHelloLowercase, 1),
		)
		legacyHelloSpeculative := bsoncore.BuildDocumentFromElements(nil,
			bsoncore.AppendInt32Element(nil, handshake.LegacyHello, 1),
			bsoncore.AppendDocumentElement(nil, "speculativeAuthenticate", emptyDoc),
		)
		legacyHelloSpeculativeLowercase := bsoncore.BuildDocumentFromElements(nil,
			bsoncore.AppendInt32Element(nil, handshake.LegacyHelloLowercase, 1),
			bsoncore.AppendDocumentElement(nil, "speculativeAuthenticate", emptyDoc),
		)

		testCases := []struct {
			name        string
			commandName string
			command     bsoncore.Document
			redacted    bool
		}{
			{"legacy hello", handshake.LegacyHello, legacyHello, false},
			{"legacy hello lowercase", handshake.LegacyHelloLowercase, legacyHelloLowercase, false},
			{"legacy hello speculative auth", handshake.LegacyHello, legacyHelloSpeculative, true},
			{"legacy hello speculative auth lowercase", handshake.LegacyHello, legacyHelloSpeculativeLowercase, true},
		}
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				canMonitor := (&Operation{}).redactCommand(tc.commandName, tc.command)
				assert.Equal(t, tc.redacted, canMonitor, "expected redacted %v, got %v", tc.redacted, canMonitor)
			})
		}
	})
}

// testLogSink records the key/value pairs of every message it is given.
type testLogSink struct {
	keysAndValues [][]any
}

func (s *testLogSink) Info(_ int, _ string, keysAndValues ...any) {
	s.keysAndValues = append(s.keysAndValues, keysAndValues)
}

func (s *testLogSink) Error(_ error, _ string, keysAndValues ...any) {
	s.keysAndValues = append(s.keysAndValues, keysAndValues)
}

func (s *testLogSink) value(key string) (any, bool) {
	for _, kv := range s.keysAndValues {
		for i := 0; i+1 < len(kv); i += 2 {
			if k, ok := kv[i].(string); ok && k == key {
				return kv[i+1], true
			}
		}
	}
	return nil, false
}

func TestRedactFinishedInformationError(t *testing.T) {
	t.Parallel()

	secret := "s3cr3t-sasl-payload"
	serverReply := bsoncore.BuildDocumentFromElements(nil,
		bsoncore.AppendDoubleElement(nil, "ok", 0),
		bsoncore.AppendInt32Element(nil, "code", 18),
		bsoncore.AppendStringElement(nil, "codeName", "AuthenticationFailed"),
		bsoncore.AppendStringElement(nil, "errmsg", "Authentication failed: "+secret),
		bsoncore.AppendStringElement(nil, "payload", secret),
	)
	serverErr := ExtractErrorFromServerResponse(serverReply)
	networkErr := Error{
		Message: "connection(localhost:27017) socket was unexpectedly closed",
		Labels:  []string{NetworkError},
		Wrapped: io.EOF,
	}

	t.Run("redacts a server error for a sensitive command", func(t *testing.T) {
		t.Parallel()

		got := redactFinishedInformationError(finishedInformation{
			cmdName:  "saslStart",
			redacted: true,
			cmdErr:   serverErr,
		})

		var cmdErr Error
		assert.True(t, errors.As(got, &cmdErr), "expected a driver.Error, got %T", got)
		assert.Equal(t, int32(18), cmdErr.Code, "expected the error code to be kept")
		assert.Equal(t, "AuthenticationFailed", cmdErr.Name, "expected the code name to be kept")
		assert.Nil(t, cmdErr.Raw, "expected the raw reply to be dropped")
		assert.NotContains(t, got.Error(), secret,
			"expected the server error message to be dropped")
	})

	t.Run("keeps the error labels", func(t *testing.T) {
		t.Parallel()

		labeled := serverErr.(Error)
		labeled.Labels = []string{TransientTransactionError}

		got := redactFinishedInformationError(finishedInformation{
			cmdName:  "saslContinue",
			redacted: true,
			cmdErr:   labeled,
		})

		var cmdErr Error
		assert.True(t, errors.As(got, &cmdErr), "expected a driver.Error, got %T", got)
		assert.Equal(t, []string{TransientTransactionError}, cmdErr.Labels,
			"expected the error labels to be kept")
	})

	t.Run("redacts a legacy handshake query failure", func(t *testing.T) {
		t.Parallel()

		got := redactFinishedInformationError(finishedInformation{
			cmdName:  handshake.LegacyHello,
			redacted: true,
			cmdErr:   QueryFailureError{Message: "command failure", Response: serverReply},
		})

		assert.NotContains(t, got.Error(), secret, "expected the response document to be dropped")
	})

	t.Run("does not redact a client error for a sensitive command", func(t *testing.T) {
		t.Parallel()

		got := redactFinishedInformationError(finishedInformation{
			cmdName:  "saslStart",
			redacted: true,
			cmdErr:   networkErr,
		})

		assert.Equal(t, networkErr.Error(), got.Error(), "expected the network error to be kept")
		assert.ErrorIs(t, got, io.EOF, "expected the wrapped error to be kept")
	})

	t.Run("does not redact a command that can be monitored", func(t *testing.T) {
		t.Parallel()

		got := redactFinishedInformationError(finishedInformation{
			cmdName: "find",
			cmdErr:  serverErr,
		})

		assert.Equal(t, serverErr, got, "expected the error to be unchanged")
	})

	t.Run("publishFinishedEvent redacts the event and the log message", func(t *testing.T) {
		t.Parallel()

		var failed *event.CommandFailedEvent
		sink := &testLogSink{}
		op := Operation{
			CommandMonitor: &event.CommandMonitor{
				Failed: func(_ context.Context, evt *event.CommandFailedEvent) { failed = evt },
			},
			Logger: &logger.Logger{
				ComponentLevels:   map[logger.Component]logger.Level{logger.ComponentCommand: logger.LevelDebug},
				Sink:              sink,
				MaxDocumentLength: logger.DefaultMaxDocumentLength,
			},
		}
		op.publishFinishedEvent(context.Background(), finishedInformation{
			cmdName:  "saslStart",
			redacted: true,
			cmdErr:   serverErr,
			response: serverReply,
		})

		assert.NotNil(t, failed, "expected a CommandFailedEvent")
		assert.NotContains(t, failed.Failure.Error(), secret,
			"expected the event failure to be redacted")

		failure, ok := sink.value(logger.KeyFailure)
		assert.True(t, ok, "expected the log message to carry a failure")
		assert.NotContains(t, fmt.Sprint(failure), secret,
			"expected the logged failure to be redacted")
	})
}
