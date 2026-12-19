// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package auth

import (
	"regexp"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
)

func TestCreatePatternsForGlobs(t *testing.T) {
	t.Run("transform allowedHosts patterns", func(t *testing.T) {
		hosts := []string{
			"*.mongodb.net",
			"*.mongodb-qa.net",
			"*.mongodb-dev.net",
			"*.mongodbgov.net",
			"localhost",
			"127.0.0.1",
			"::1",
			"*.mongo.com",
		}

		check, err := createPatternsForGlobs(hosts)
		assert.NoError(t, err)
		assert.Equal(t,
			[]*regexp.Regexp{
				regexp.MustCompile(`^.*[.]mongodb[.]net(:\d+)?$`),
				regexp.MustCompile(`^.*[.]mongodb-qa[.]net(:\d+)?$`),
				regexp.MustCompile(`^.*[.]mongodb-dev[.]net(:\d+)?$`),
				regexp.MustCompile(`^.*[.]mongodbgov[.]net(:\d+)?$`),
				regexp.MustCompile(`^localhost(:\d+)?$`),
				regexp.MustCompile(`^127[.]0[.]0[.]1(:\d+)?$`),
				regexp.MustCompile(`^::1(:\d+)?$`),
				regexp.MustCompile(`^.*[.]mongo[.]com(:\d+)?$`),
			},
			check,
		)
	})

	t.Run("glob characters are matched literally", func(t *testing.T) {
		tests := []struct {
			name    string
			glob    string
			allowed []string
			blocked []string
		}{
			{
				name:    "bracketed IPv6 literal is not a character class",
				glob:    "[2001:db8::1]",
				allowed: []string{"[2001:db8::1]", "[2001:db8::1]:27017"},
				blocked: []string{"d:27017", "0:27017", "8", "b"},
			},
			{
				name:    "pipe does not split the glob into alternatives",
				glob:    "example.com|evil.net",
				blocked: []string{"example.com:27017", "example.commmm", "evil.net:27017"},
			},
			{
				name:    "question mark is not a quantifier",
				glob:    "host?.example.com",
				allowed: []string{"host?.example.com:27017"},
				blocked: []string{"hos.example.com:27017", "host1.example.com:27017"},
			},
			{
				name:    "leading wildcard still matches nested subdomains",
				glob:    "*.mongodb.net",
				allowed: []string{"cluster0.mongodb.net", "a.b.mongodb.net:27017"},
				blocked: []string{"notmongodb.net:27017"},
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				patterns, err := createPatternsForGlobs([]string{test.glob})
				assert.NoError(t, err)
				assert.Equal(t, 1, len(patterns))

				for _, address := range test.allowed {
					assert.True(t, patterns[0].MatchString(address),
						"expected glob %q to match address %q, pattern is %q",
						test.glob, address, patterns[0].String())
				}
				for _, address := range test.blocked {
					assert.False(t, patterns[0].MatchString(address),
						"expected glob %q not to match address %q, pattern is %q",
						test.glob, address, patterns[0].String())
				}
			})
		}
	})
}
