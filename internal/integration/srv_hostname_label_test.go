// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package integration

import (
	"context"
	"crypto/tls"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/integration/mtest"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/dns"
)

// TestSRVHostnameLabelRequirement implements prose test 16 from the initial DNS seedlist discovery spec: "Do not
// connect to a host outside the SRV domain through a crafted returned address".
//
// Only the SRV lookup is stubbed. localhost.test.build.10gen.cc is resolved through real A records and stands in
// for the attacker's server.
func TestSRVHostnameLabelRequirement(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().Topologies(mtest.Single).CreateClient(false))

	// mongodb+srv enables TLS, so the server must have been started with TLS. This mirrors the SSL check in the
	// other seedlist discovery tests.
	if os.Getenv("SSL") != "ssl" {
		mt.Skip("skipping SRV prose test 16: it requires a server with TLS enabled (SSL=ssl)")
	}

	// stubSRV stubs only the SRV lookup; TXT lookups still use the real resolver. The tests below must not run in
	// parallel because setDefaultResolver replaces the process-wide resolver.
	stubSRV := func(mt *mtest.T, target string) {
		setDefaultResolver(mt, &dns.Resolver{
			LookupSRV: func(_, _, name string) (string, []*net.SRV, error) {
				return name, []*net.SRV{{Target: target, Port: 27017}}, nil
			},
			LookupTXT: dns.DefaultResolver.LookupTXT,
		})
	}

	connectAndPing := func(uri string) (heartbeats int32, err error) {
		monitor := &event.ServerMonitor{
			ServerHeartbeatSucceeded: func(*event.ServerHeartbeatSucceededEvent) {
				atomic.AddInt32(&heartbeats, 1)
			},
		}
		opts := options.Client().
			ApplyURI(uri).
			SetServerSelectionTimeout(2 * time.Second).
			SetServerMonitor(monitor).
			// Equivalent to tlsInsecure=true: host name verification must not be what stops the connection.
			SetTLSConfig(&tls.Config{InsecureSkipVerify: true})

		client, err := mongo.Connect(opts)
		if err != nil {
			return atomic.LoadInt32(&heartbeats), err
		}
		defer func() { _ = client.Disconnect(context.Background()) }()

		pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = client.Ping(pingCtx, readpref.Nearest())
		return atomic.LoadInt32(&heartbeats), err
	}

	mt.Run("control", func(mt *mtest.T) {
		stubSRV(mt, "localhost.test.build.10gen.cc")
		_, err := connectAndPing("mongodb+srv://test1.test.build.10gen.cc")
		assert.NoError(mt, err, "expected the control case to connect and ping")
	})

	attackCases := map[string]string{
		"brackets":        "[localhost.test.build.10gen.cc].mongodb.com",
		"slash":           "localhost.test.build.10gen.cc/mongodb.com",
		"slash dot":       "localhost.test.build.10gen.cc/.mongodb.com",
		"hash":            "localhost.test.build.10gen.cc#.mongodb.com",
		"question mark":   "localhost.test.build.10gen.cc?.mongodb.com",
		"backslash":       "localhost.test.build.10gen.cc\\.mongodb.com",
		"colon port":      "localhost.test.build.10gen.cc:27017.mongodb.com",
		"comma":           "localhost.test.build.10gen.cc,x.mongodb.com",
		"nul":             "localhost.test.build.10gen.cc\x00.mongodb.com",
		"percent encoded": "localhost%2Etest%2Ebuild%2E10gen%2Ecc.mongodb.com",
	}
	for name, target := range attackCases {
		mt.Run("attack/"+name, func(mt *mtest.T) {
			stubSRV(mt, target)
			heartbeats, err := connectAndPing("mongodb+srv://blogs.mongodb.com")
			assert.Equal(mt, int32(0), heartbeats, "expected no successful heartbeats for target %q", target)
			assert.Error(mt, err, "expected an error for target %q", target)
		})
	}

	// TODO(GODRIVER-3953): run every attack case again with srvAllowedHostsSuffix=mongodb.com once the option is
	// supported.
}
