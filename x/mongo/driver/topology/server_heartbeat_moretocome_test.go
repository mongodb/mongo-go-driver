// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package topology

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/mongo/address"
)

// serveUnparseableHello answers every request with an OP_MSG whose flagBits are the given
// value and whose body is not a valid section.
func serveUnparseableHello(ln net.Listener, flagBits uint32) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			hdr := make([]byte, 16)
			if _, err := io.ReadFull(conn, hdr); err != nil {
				return
			}
			n := binary.LittleEndian.Uint32(hdr[0:4])
			if _, err := io.CopyN(io.Discard, conn, int64(n)-16); err != nil {
				return
			}
			body := make([]byte, 7) // flagBits plus 3 stray bytes
			binary.LittleEndian.PutUint32(body, flagBits)
			out := make([]byte, 16, 16+len(body))
			binary.LittleEndian.PutUint32(out[0:], uint32(16+len(body)))
			binary.LittleEndian.PutUint32(out[4:], 1)
			binary.LittleEndian.PutUint32(out[8:], binary.LittleEndian.Uint32(hdr[4:8]))
			binary.LittleEndian.PutUint32(out[12:], 2013) // OP_MSG
			_, _ = conn.Write(append(out, body...))
		}(conn)
	}
}

// A failed heartbeat must wait for the heartbeat interval before the next check, even when the
// failed reply had the moreToCome flag set (which marks the connection as streaming).
func TestServerHeartbeatFailureWithMoreToComeWaits(t *testing.T) {
	for _, tc := range []struct {
		name     string
		flagBits uint32
	}{
		{"moreToCome clear", 0x00},
		{"moreToCome set", 0x02},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			defer func() { _ = ln.Close() }()
			go serveUnparseableHello(ln, tc.flagBits)

			var failed atomic.Int64
			server := NewServer(
				address.Address(ln.Addr().String()),
				bson.NewObjectID(),
				defaultConnectionTimeout,
				WithServerMonitor(func(*event.ServerMonitor) *event.ServerMonitor {
					return &event.ServerMonitor{
						ServerHeartbeatFailed: func(*event.ServerHeartbeatFailedEvent) { failed.Add(1) },
					}
				}),
				WithHeartbeatInterval(func(time.Duration) time.Duration { return 200 * time.Millisecond }),
			)
			require.NoError(t, server.Connect(nil))
			defer func() { _ = server.Disconnect(context.Background()) }()

			time.Sleep(2 * time.Second)

			// With a 200 ms interval and the 500 ms minimum between checks, a couple of seconds
			// allow a handful of checks. A tight loop gives thousands.
			assert.Less(t, failed.Load(), int64(20), "heartbeat failures in 2s with flagBits=%#x", tc.flagBits)
		})
	}
}
