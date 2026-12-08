// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package connstring_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/connstring"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/dns"
)

func TestAppName(t *testing.T) {
	tests := []struct {
		s        string
		expected string
		err      bool
	}{
		{s: "appName=Funny", expected: "Funny"},
		{s: "appName=awesome", expected: "awesome"},
		{s: "appName=", expected: ""},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.AppName)
			}
		})
	}
}

func TestAuthMechanism(t *testing.T) {
	tests := []struct {
		s        string
		expected string
		err      bool
	}{
		{s: "authMechanism=scram-sha-1", expected: "scram-sha-1"},
		{s: "authMechanism=scram-sha-256", expected: "scram-sha-256"},
		{s: "authMechanism=plain", expected: "plain"},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://user:pass@localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.AuthMechanism)
			}
		})
	}
}

func TestAuthSource(t *testing.T) {
	tests := []struct {
		s        string
		expected string
		err      bool
	}{
		{s: "foobar?authSource=bazqux", expected: "bazqux"},
		{s: "foobar", expected: "foobar"},
		{s: "", expected: "admin"},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://user:pass@localhost/%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.AuthSource)
			}
		})
	}

	tests = []struct {
		s        string
		expected string
		err      bool
	}{
		{s: "authMechanismProperties=ENVIRONMENT:gcp,TOKEN_RESOURCE:mongodb://test-cluster", expected: "$external"},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://test.mongodb.net/?authMechanism=MONGODB-OIDC&/%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.AuthSource)
			}
		})
	}
}

func TestConnect(t *testing.T) {
	tests := []struct {
		s        string
		expected connstring.ConnectMode
		err      bool
	}{
		{s: "connect=automatic", expected: connstring.AutoConnect},
		{s: "connect=AUTOMATIC", expected: connstring.AutoConnect},
		{s: "connect=direct", expected: connstring.SingleConnect},
		{s: "connect=blah", err: true},
		// Combinations of connect and directConnection where connect is set first - conflicting combinations must
		// error.
		{s: "connect=automatic&directConnection=true", err: true},
		{s: "connect=automatic&directConnection=false", expected: connstring.AutoConnect},
		{s: "connect=direct&directConnection=true", expected: connstring.SingleConnect},
		{s: "connect=direct&directConnection=false", err: true},
		// Combinations of connect and directConnection where directConnection is set first.
		{s: "directConnection=true&connect=automatic", err: true},
		{s: "directConnection=false&connect=automatic", expected: connstring.AutoConnect},
		{s: "directConnection=true&connect=direct", expected: connstring.SingleConnect},
		{s: "directConnection=false&connect=direct", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.Connect)
			}
		})
	}
}

func TestDirectConnection(t *testing.T) {
	testCases := []struct {
		s        string
		expected bool
		err      bool
	}{
		{"directConnection=true", true, false},
		{"directConnection=false", false, false},
		{"directConnection=TRUE", true, false},
		{"directConnection=FALSE", false, false},
		{"directConnection=blah", false, true},
	}

	for _, tc := range testCases {
		s := fmt.Sprintf("mongodb://localhost/?%s", tc.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if tc.err {
				assert.NotNil(t, err, "expected error, got nil")
				return
			}

			assert.Nil(t, err, "expected no error, got %v", err)
			assert.Equal(t, tc.expected, cs.DirectConnection, "expected DirectConnection value %v, got %v", tc.expected,
				cs.DirectConnection)
			assert.True(t, cs.DirectConnectionSet, "expected DirectConnectionSet to be true, got false")
		})
	}
}

func TestConnectTimeout(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "connectTimeoutMS=10", expected: time.Duration(10) * time.Millisecond},
		{s: "connectTimeoutMS=100", expected: time.Duration(100) * time.Millisecond},
		{s: "connectTimeoutMS=-2", err: true},
		{s: "connectTimeoutMS=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.ConnectTimeout)
				require.True(t, cs.ConnectTimeoutSet)
			}
		})
	}
}

func TestHeartbeatInterval(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "heartbeatIntervalMS=10", expected: time.Duration(10) * time.Millisecond},
		{s: "heartbeatIntervalMS=100", expected: time.Duration(100) * time.Millisecond},
		{s: "heartbeatIntervalMS=-2", err: true},
		{s: "heartbeatIntervalMS=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.HeartbeatInterval)
			}
		})
	}
}

func TestLocalThreshold(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "localThresholdMS=0", expected: time.Duration(0) * time.Millisecond},
		{s: "localThresholdMS=10", expected: time.Duration(10) * time.Millisecond},
		{s: "localThresholdMS=100", expected: time.Duration(100) * time.Millisecond},
		{s: "localThresholdMS=-2", err: true},
		{s: "localThresholdMS=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.LocalThreshold)
			}
		})
	}
}

func TestMaxConnIdleTime(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "maxIdleTimeMS=10", expected: time.Duration(10) * time.Millisecond},
		{s: "maxIdleTimeMS=100", expected: time.Duration(100) * time.Millisecond},
		{s: "maxIdleTimeMS=-2", err: true},
		{s: "maxIdleTimeMS=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.MaxConnIdleTime)
			}
		})
	}
}

func TestMaxPoolSize(t *testing.T) {
	tests := []struct {
		s        string
		expected uint64
		err      bool
	}{
		{s: "maxPoolSize=10", expected: 10},
		{s: "maxPoolSize=100", expected: 100},
		{s: "maxPoolSize=-2", err: true},
		{s: "maxPoolSize=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.True(t, cs.MaxPoolSizeSet)
				require.Equal(t, test.expected, cs.MaxPoolSize)
			}
		})
	}
}

func TestMinPoolSize(t *testing.T) {
	tests := []struct {
		s        string
		expected uint64
		err      bool
	}{
		{s: "minPoolSize=10", expected: 10},
		{s: "minPoolSize=100", expected: 100},
		{s: "minPoolSize=-2", err: true},
		{s: "minPoolSize=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.True(t, cs.MinPoolSizeSet)
				require.Equal(t, test.expected, cs.MinPoolSize)
			}
		})
	}
}

func TestMaxConnecting(t *testing.T) {
	tests := []struct {
		s        string
		expected uint64
		err      bool
	}{
		{s: "maxConnecting=10", expected: 10},
		{s: "maxConnecting=100", expected: 100},
		{s: "maxConnecting=-2", err: true},
		{s: "maxConnecting=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.True(t, cs.MaxConnectingSet)
				require.Equal(t, test.expected, cs.MaxConnecting)
			}
		})
	}
}

func TestReadPreference(t *testing.T) {
	tests := []struct {
		s        string
		expected string
		err      bool
	}{
		{s: "readPreference=primary", expected: "primary"},
		{s: "readPreference=secondaryPreferred", expected: "secondaryPreferred"},
		{s: "readPreference=something", expected: "something"}, // we don't validate here
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.ReadPreference)
			}
		})
	}
}

func TestReadPreferenceTags(t *testing.T) {
	tests := []struct {
		s        string
		expected []map[string]string
		err      bool
	}{
		{s: "", expected: nil},
		{s: "readPreferenceTags=one:1", expected: []map[string]string{{"one": "1"}}},
		{s: "readPreferenceTags=one:1,two:2", expected: []map[string]string{{"one": "1", "two": "2"}}},
		{s: "readPreferenceTags=one:1&readPreferenceTags=two:2", expected: []map[string]string{{"one": "1"}, {"two": "2"}}},
		{s: "readPreferenceTags=one:1:3,two:2", err: true},
		{s: "readPreferenceTags=one:1&readPreferenceTags=two:2&readPreferenceTags=", expected: []map[string]string{{"one": "1"}, {"two": "2"}, {}}},
		{s: "readPreferenceTags=", expected: []map[string]string{{}}},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.ReadPreferenceTagSets)
			}
		})
	}
}

func TestMaxStaleness(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "maxStaleness=10", expected: time.Duration(10) * time.Second},
		{s: "maxStaleness=100", expected: time.Duration(100) * time.Second},
		{s: "maxStaleness=-2", err: true},
		{s: "maxStaleness=gsdge", err: true},
	}
	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.MaxStaleness)
			}
		})
	}
}

func TestReplicaSet(t *testing.T) {
	tests := []struct {
		s        string
		expected string
		err      bool
	}{
		{s: "replicaSet=auto", expected: "auto"},
		{s: "replicaSet=rs0", expected: "rs0"},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.ReplicaSet)
			}
		})
	}
}

func TestRetryWrites(t *testing.T) {
	tests := []struct {
		s        string
		expected bool
		err      bool
	}{
		{s: "retryWrites=true", expected: true},
		{s: "retryWrites=false", expected: false},
		{s: "retryWrites=foobar", expected: false, err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.expected, cs.RetryWrites)
			require.True(t, cs.RetryWritesSet)
		})
	}
}

func TestRetryReads(t *testing.T) {
	tests := []struct {
		s        string
		expected bool
		err      bool
	}{
		{s: "retryReads=true", expected: true},
		{s: "retryReads=false", expected: false},
		{s: "retryReads=foobar", expected: false, err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.expected, cs.RetryReads)
			require.True(t, cs.RetryReadsSet)
		})
	}
}

func TestScheme(t *testing.T) {
	// Can't unit test 'mongodb+srv' because that requires networking.  Tested
	// in x/mongo/driver/topology/initial_dns_seedlist_discovery_test.go
	cs, err := connstring.ParseAndValidate("mongodb://localhost/")
	require.NoError(t, err)
	require.Equal(t, cs.Scheme, "mongodb")
	require.Equal(t, cs.Scheme, connstring.SchemeMongoDB)
}

func TestServerSelectionTimeout(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "serverSelectionTimeoutMS=10", expected: time.Duration(10) * time.Millisecond},
		{s: "serverSelectionTimeoutMS=100", expected: time.Duration(100) * time.Millisecond},
		{s: "serverSelectionTimeoutMS=-2", err: true},
		{s: "serverSelectionTimeoutMS=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.ServerSelectionTimeout)
				require.True(t, cs.ServerSelectionTimeoutSet)
			}
		})
	}
}

func TestSocketTimeout(t *testing.T) {
	tests := []struct {
		s        string
		expected time.Duration
		err      bool
	}{
		{s: "socketTimeoutMS=10", expected: time.Duration(10) * time.Millisecond},
		{s: "socketTimeoutMS=100", expected: time.Duration(100) * time.Millisecond},
		{s: "socketTimeoutMS=-2", err: true},
		{s: "socketTimeoutMS=gsdge", err: true},
	}

	for _, test := range tests {
		s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
		t.Run(s, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(s)
			if test.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, test.expected, cs.SocketTimeout)
				require.True(t, cs.SocketTimeoutSet)
			}
		})
	}
}

func TestCompressionOptions(t *testing.T) {
	tests := []struct {
		name        string
		uriOptions  string
		compressors []string
		zlibLevel   int
		zstdLevel   int
		err         bool
	}{
		{name: "SingleCompressor", uriOptions: "compressors=zlib", compressors: []string{"zlib"}},
		{name: "MultiCompressors", uriOptions: "compressors=snappy,zlib", compressors: []string{"snappy", "zlib"}},
		{name: "ZlibWithLevel", uriOptions: "compressors=zlib&zlibCompressionLevel=7", compressors: []string{"zlib"}, zlibLevel: 7},
		{name: "DefaultZlibLevel", uriOptions: "compressors=zlib&zlibCompressionLevel=-1", compressors: []string{"zlib"}, zlibLevel: 6},
		{name: "InvalidZlibLevel", uriOptions: "compressors=zlib&zlibCompressionLevel=-2", compressors: []string{"zlib"}, err: true},
		{name: "ZstdWithLevel", uriOptions: "compressors=zstd&zstdCompressionLevel=20", compressors: []string{"zstd"}, zstdLevel: 20},
		{name: "DefaultZstdLevel", uriOptions: "compressors=zstd&zstdCompressionLevel=-1", compressors: []string{"zstd"}, zstdLevel: 6},
		{name: "InvalidZstdLevel", uriOptions: "compressors=zstd&zstdCompressionLevel=30", compressors: []string{"zstd"}, err: true},
	}

	for _, tc := range tests {
		uri := fmt.Sprintf("mongodb://localhost/?%s", tc.uriOptions)
		t.Run(tc.name, func(t *testing.T) {
			cs, err := connstring.ParseAndValidate(uri)
			if tc.err {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.compressors, cs.Compressors)
				if tc.zlibLevel != 0 {
					assert.Equal(t, tc.zlibLevel, cs.ZlibLevel)
				}
				if tc.zstdLevel != 0 {
					assert.Equal(t, tc.zstdLevel, cs.ZstdLevel)
				}
			}
		})
	}
}

func TestDisableCertificateRevocationCheck(t *testing.T) {
	t.Run("parsing", func(t *testing.T) {
		tests := []struct {
			s        string
			expected bool
			set      bool
			err      bool
		}{
			{s: "tlsDisableCertificateRevocationCheck=true", expected: true, set: true},
			{s: "tlsDisableCertificateRevocationCheck=false", expected: false, set: true},
			{s: "tls=true", set: false},
			{s: "tlsDisableCertificateRevocationCheck=yes", err: true},
			{s: "tlsDisableCertificateRevocationCheck=", err: true},
		}

		for _, test := range tests {
			s := fmt.Sprintf("mongodb://localhost/?%s", test.s)
			t.Run(s, func(t *testing.T) {
				cs, err := connstring.ParseAndValidate(s)
				if test.err {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, test.set, cs.SSLDisableCertificateRevocationCheckSet,
					"expected SSLDisableCertificateRevocationCheckSet to be %v", test.set)
				assert.Equal(t, test.expected, cs.SSLDisableCertificateRevocationCheck,
					"expected SSLDisableCertificateRevocationCheck to be %v", test.expected)
			})
		}
	})

	// The OCSP support specification requires an error whenever tlsDisableCertificateRevocationCheck is present
	// alongside tlsInsecure or tlsDisableOCSPEndpointCheck, regardless of the values they are set to.
	t.Run("mutually exclusive options", func(t *testing.T) {
		const (
			insecureMsg = "sslInsecure/tlsInsecure cannot be used with tlsDisableCertificateRevocationCheck"
			endpointMsg = "tlsDisableOCSPEndpointCheck cannot be used with tlsDisableCertificateRevocationCheck"
		)

		conflicts := map[string]string{
			"tlsInsecure":                 insecureMsg,
			"sslInsecure":                 insecureMsg,
			"tlsDisableOCSPEndpointCheck": endpointMsg,
		}
		values := []string{"true", "false"}

		for conflict, wantErr := range conflicts {
			for _, v1 := range values {
				for _, v2 := range values {
					// Assert both key orderings produce an error.
					for _, s := range []string{
						fmt.Sprintf("%s=%s&tlsDisableCertificateRevocationCheck=%s", conflict, v1, v2),
						fmt.Sprintf("tlsDisableCertificateRevocationCheck=%s&%s=%s", v2, conflict, v1),
					} {
						uri := fmt.Sprintf("mongodb://localhost/?%s", s)
						t.Run(uri, func(t *testing.T) {
							_, err := connstring.ParseAndValidate(uri)
							require.EqualError(t, err, "error validating uri: "+wantErr)
						})
					}
				}
			}
		}
	})
}

// TestImplicitTLS pins which URI options enable TLS by their presence alone. The set is
// documented on options.ClientOptions.ApplyURI. Keep the two in sync, and this is a
// test about parsing, not validation.
func TestImplicitTLS(t *testing.T) {
	tests := []struct {
		opts    string
		wantSSL bool
	}{
		// Options that supply TLS material.
		{opts: "tlsCAFile=/certs/ca.pem", wantSSL: true},
		{opts: "sslCertificateAuthorityFile=/certs/ca.pem", wantSSL: true},
		{opts: "tlsCertificateKeyFile=/certs/client.pem", wantSSL: true},
		{opts: "sslClientCertificateKeyFile=/certs/client.pem", wantSSL: true},
		{opts: "tlsCertificateFile=/certs/cert.pem", wantSSL: true},
		{opts: "tlsPrivateKeyFile=/certs/key.pem", wantSSL: true},

		// Options that only modify TLS behavior but still enable it.
		{opts: "tlsDisableOCSPEndpointCheck=true", wantSSL: true},
		{opts: "tlsDisableCertificateRevocationCheck=true", wantSSL: true},

		// Enabling TLS does not depend on the value: false enables it just the same.
		{opts: "tlsDisableOCSPEndpointCheck=false", wantSSL: true},
		{opts: "tlsDisableCertificateRevocationCheck=false", wantSSL: true},

		// Options that do not enable TLS on their own.
		{opts: "tlsInsecure=true", wantSSL: false},
		{opts: "sslInsecure=true", wantSSL: false},
		{opts: "tlsCertificateKeyFilePassword=hunter2", wantSSL: false},
		{opts: "sslClientCertificateKeyPassword=hunter2", wantSSL: false},

		// Options are applied in the order they appear, so an explicit tls=false only sticks
		// when it comes after the option that would enable TLS.
		{opts: "tls=false&tlsCAFile=/certs/ca.pem", wantSSL: true},
		{opts: "tlsCAFile=/certs/ca.pem&tls=false", wantSSL: false},
	}

	for _, test := range tests {
		uri := fmt.Sprintf("mongodb://localhost/?%s", test.opts)
		t.Run(uri, func(t *testing.T) {
			cs, err := connstring.Parse(uri)
			require.NoError(t, err, "Parse error: %v", err)
			require.Equal(t, test.wantSSL, cs.SSL, "expected SSL to be %v", test.wantSSL)
		})
	}
}

// TestParseErrorsDoNotDiscloseURIContents verifies that a parse error names the
// class of failure, and the faulty component or known option where there is
// one, but never quotes the connection string, which may carry credentials.
func TestParseErrorsDoNotDiscloseURIContents(t *testing.T) {
	const (
		secret     = "SENTINELpassword1234"
		secretUser = "user:" + secret + "@"
	)

	tests := []struct {
		name    string
		uri     string
		want    error
		wantMsg string
	}{
		// Malformed connection string.
		{
			name:    "invalid scheme",
			uri:     secret + "://" + secretUser + "localhost/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: `error parsing uri: invalid connection string: scheme must be "mongodb" or "mongodb+srv"`,
		},
		{
			name:    "unescaped @ sign in user info",
			uri:     "mongodb://user:" + secret + "@x@localhost/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: unescaped @ sign in user info",
		},
		{
			name:    "query without a slash",
			uri:     "mongodb://" + secretUser + "localhost?maxPoolSize=1",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: must have a / before the query ?",
		},
		{
			name:    "no hosts",
			uri:     "mongodb://" + secretUser + "/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: must have at least 1 host",
		},

		// Invalid username or password.
		{
			name:    "unescaped slash in username",
			uri:     "mongodb://us/" + secret + ":pw@localhost/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: unescaped slash in username",
		},
		{
			name:    "unescaped colon in password",
			uri:     "mongodb://user:" + secret + ":x@localhost/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: unescaped colon in password",
		},
		{
			name:    "unescaped slash in password",
			uri:     "mongodb://user:" + secret + "/x@localhost/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: unescaped slash in password",
		},
		{
			name:    "invalid percent-encoding in the username",
			uri:     "mongodb://" + secret + "%zz:pw@localhost/",
			want:    connstring.ErrInvalidPercentEncoding,
			wantMsg: "error parsing uri: invalid percent-encoding in username",
		},
		{
			name:    "invalid percent-encoding in the password",
			uri:     "mongodb://user:" + secret + "%zz@localhost:27017/",
			want:    connstring.ErrInvalidPercentEncoding,
			wantMsg: "error parsing uri: invalid percent-encoding in password",
		},

		// Invalid host, port, or database name.
		{
			name:    "invalid percent-encoding in a host",
			uri:     "mongodb://" + secret + "%zz/",
			want:    connstring.ErrInvalidPercentEncoding,
			wantMsg: "error parsing uri: invalid percent-encoding in host",
		},
		{
			name:    "too many colons in a host",
			uri:     "mongodb://" + secretUser + secret + ":a:b/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: invalid host: too many colons in address",
		},
		{
			name:    "missing bracket in a host",
			uri:     "mongodb://" + secretUser + "[::1/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: invalid host: missing ']' in address",
		},
		{
			name:    "non-integer port",
			uri:     "mongodb://localhost:" + secret + "/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: port must be an integer",
		},
		{
			name:    "out-of-range port",
			uri:     "mongodb://" + secretUser + "localhost:99999/",
			want:    connstring.ErrInvalidConnString,
			wantMsg: "error parsing uri: invalid connection string: port must be in the range [1, 65535]",
		},
		{
			name:    "invalid percent-encoding in the database name",
			uri:     "mongodb://localhost/" + secret + "%zz",
			want:    connstring.ErrInvalidPercentEncoding,
			wantMsg: "error parsing uri: invalid percent-encoding in database name",
		},

		// Invalid option keys.
		{
			name:    "option without a value",
			uri:     "mongodb://localhost/?" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: "error parsing uri: invalid option: must be a key=value pair",
		},
		{
			name:    "empty option key",
			uri:     "mongodb://localhost/?=" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: "error parsing uri: invalid option: key must not be empty",
		},
		{
			name:    "invalid percent-encoding in an option key",
			uri:     "mongodb://localhost/?" + secret + "%zz=1",
			want:    connstring.ErrInvalidOption,
			wantMsg: "error parsing uri: invalid option: invalid percent-encoding in key",
		},
		{
			name:    "invalid percent-encoding in an unknown option's value",
			uri:     "mongodb://localhost/?" + secret + "=%zz",
			want:    connstring.ErrInvalidOption,
			wantMsg: "error parsing uri: invalid option: invalid percent-encoding in value",
		},

		// Invalid option values.
		{
			name:    "invalid option value",
			uri:     "mongodb://localhost:27017/?maxPoolSize=" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "maxPoolSize": invalid value`,
		},
		{
			name:    "option key is reported in its canonical spelling",
			uri:     "mongodb://localhost:27017/?MAXPOOLSIZE=" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "maxPoolSize": invalid value`,
		},
		{
			name:    "invalid percent-encoding in an option value",
			uri:     "mongodb://localhost:27017/?maxPoolSize=%zz",
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "maxPoolSize": invalid percent-encoding in value`,
		},
		{
			name:    "connect conflicts with directConnection",
			uri:     "mongodb://" + secretUser + "localhost/?directConnection=true&connect=automatic",
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "connect": conflicts with "directConnection"`,
		},
		{
			name:    "tls and ssl differ",
			uri:     "mongodb://" + secretUser + "localhost/?tls=true&ssl=false",
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "ssl": tls and ssl options, when both specified, must be equivalent`,
		},
		{
			name:    "srvMaxHosts on a non-SRV URI",
			uri:     "mongodb://" + secretUser + "localhost/?srvMaxHosts=1",
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "srvMaxHosts": requires the "mongodb+srv" scheme`,
		},
		{
			name:    "empty authSource",
			uri:     "mongodb://" + secretUser + "localhost/?authSource=",
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "authSource": must not be empty`,
		},
		{
			name:    "authSource other than $external",
			uri:     "mongodb://localhost/?authMechanism=MONGODB-X509&authSource=" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "authSource": must be "$external" for the specified auth mechanism`,
		},
		{
			name:    "unsupported auth mechanism",
			uri:     "mongodb://localhost/?authMechanism=" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "authMechanism": unsupported auth mechanism`,
		},

		// Invalid authMechanismProperties.
		{
			name:    "authMechanismProperties pair without a colon",
			uri:     "mongodb://localhost/?authMechanism=MONGODB-OIDC&authMechanismProperties=" + secret,
			want:    connstring.ErrInvalidOption,
			wantMsg: `error parsing uri: invalid option "authMechanismProperties": each property must be a KEY:value pair`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := connstring.Parse(test.uri)
			require.ErrorIs(t, err, test.want)
			require.EqualError(t, err, test.wantMsg)
			require.NotContains(t, strings.ToLower(err.Error()), strings.ToLower(secret))
		})
	}
}

// TestValidateAuthPropertyErrors verifies that an unsupported
// authMechanismProperties key is named only if the driver knows it.
func TestValidateAuthPropertyErrors(t *testing.T) {
	const secret = "SENTINELpassword1234"

	tests := []struct {
		name    string
		uri     string
		wantMsg string
	}{
		{
			name:    "known property",
			uri:     "mongodb://localhost/?authMechanism=MONGODB-AWS&authMechanismProperties=SERVICE_NAME:" + secret,
			wantMsg: `error validating uri: invalid auth property "SERVICE_NAME" for MONGODB-AWS`,
		},
		{
			name:    "unknown property",
			uri:     "mongodb://user@localhost/?authMechanism=GSSAPI&authMechanismProperties=" + secret + ":x",
			wantMsg: "error validating uri: invalid auth property for GSSAPI",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := connstring.ParseAndValidate(test.uri)
			require.EqualError(t, err, test.wantMsg)
		})
	}
}

// TestCredentialDisclosureCorpus runs the DRIVERS-3623 credential disclosure
// corpus against Parse and Validate.
//
// The corpus belongs to the connection string specification, but the change
// that introduces it is not merged, so the pinned testdata/specifications
// submodule does not carry it. Replace this test once the specification change
// merges and the submodule pin moves, and delete the local copy so the two
// cannot diverge.
func TestCredentialDisclosureCorpus(t *testing.T) {
	var (
		sentinelPassword    = strings.ToLower("SENTINELpassword1234")
		sentinelPasswordEnc = strings.ToLower("%53%45%4E%54%49%4E%45%4C%70%61%73%73%77%6F%72%64%31%32%33%34")
	)
	const corpusPath = "testdata/credential-disclosure.json"

	content, err := os.ReadFile(corpusPath)
	require.NoError(t, err)

	var container struct {
		Tests []struct {
			Description string
			URI         string
		}
	}
	require.NoError(t, json.Unmarshal(content, &container))
	require.NotEmpty(t, container.Tests, "the corpus must not be empty")

	for _, testCase := range container.Tests {
		for _, result := range []struct {
			api string
			err error
		}{
			{
				api: "connstring.Parse",
				err: func() error {
					_, parseErr := connstring.Parse(testCase.URI)
					return parseErr
				}(),
			},
			{
				api: "ClientOptions.Validate",
				err: options.Client().ApplyURI(testCase.URI).Validate(),
			},
		} {
			t.Run(fmt.Sprintf("%s %s", testCase.Description, result.api), func(t *testing.T) {
				// Accepted URIs assert nothing further.
				if result.err == nil {
					return
				}

				message := strings.ToLower(result.err.Error())
				require.NotContains(t, message, sentinelPassword,
					"%s error for %q disclosed a credential", result.api, testCase.URI)
				require.NotContains(t, message, sentinelPasswordEnc,
					"%s error for %q disclosed a percent-encoded credential", result.api, testCase.URI)
			})
		}
	}
}

func TestParseWithOptionsReportsHostValidatorFailure(t *testing.T) {
	original := dns.DefaultResolver
	dns.DefaultResolver = &dns.Resolver{
		LookupSRV: func(_, _, _ string) (string, []*net.SRV, error) {
			return "", []*net.SRV{{Target: "cluster.mongodb.com", Port: 27017}}, nil
		},
		LookupTXT: func(string) ([]string, error) { return nil, nil },
	}
	t.Cleanup(func() { dns.DefaultResolver = original })

	errValidator := errors.New("validator failed")
	cases := []struct {
		name      string
		validator func(string) (bool, error)
		wantText  string
	}{
		{"error", func(string) (bool, error) { return false, errValidator }, "validator failed"},
		{"panic", func(string) (bool, error) { panic("boom") }, "srvHostValidator panicked"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := connstring.ParseWithOptions("mongodb+srv://user:s3cret@blogs.mongodb.com",
				connstring.ParseOptions{SRVHostValidator: c.validator})

			require.ErrorIs(t, err, connstring.ErrInvalidConnString)
			var validatorErr *dns.HostValidatorError
			require.ErrorAs(t, err, &validatorErr)
			require.ErrorContains(t, err, c.wantText)
			// The URI carries a credential that the error must not reveal.
			require.NotContains(t, err.Error(), "s3cret")
		})
	}
}
