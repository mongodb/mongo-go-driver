// Copyright (C) MongoDB, Inc. 2026-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package credproviders

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"go.mongodb.org/mongo-driver/v2/internal/assert"
	"go.mongodb.org/mongo-driver/v2/internal/require"
)

// failingTransport records the request it is given and fails it, which is how
// net/http reports a request that never reached the server.
type failingTransport struct {
	req  *http.Request
	body string
}

func (t *failingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.req = req
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		t.body = string(body)
	}
	return nil, errors.New("connect: network is unreachable")
}

// TestAssumeRoleProviderTokenNotInRequestURI asserts that the web identity
// token does not reach the request URI, and so cannot reach an error reported
// by net/http, which quotes the URI it was given.
func TestAssumeRoleProviderTokenNotInRequestURI(t *testing.T) {
	const (
		token       = "SENTINELwebidentitytoken1234"
		roleArn     = "arn:aws:iam::123456789012:role/test-role"
		sessionName = "test-session"
	)

	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte(token), 0o600))

	t.Setenv("TEST_AWS_ROLE_ARN", roleArn)
	t.Setenv("TEST_AWS_WEB_IDENTITY_TOKEN_FILE", tokenFile)
	t.Setenv("TEST_AWS_ROLE_SESSION_NAME", sessionName)

	transport := &failingTransport{}
	provider := NewAssumeRoleProvider(&http.Client{Transport: transport}, 0)
	provider.AwsRoleArnEnv = "TEST_AWS_ROLE_ARN"
	provider.AwsWebIdentityTokenFileEnv = "TEST_AWS_WEB_IDENTITY_TOKEN_FILE"
	provider.AwsRoleSessionNameEnv = "TEST_AWS_ROLE_SESSION_NAME"

	_, err := provider.Retrieve(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), token,
		"the error reported for a failed STS request disclosed the web identity token")

	require.NotNil(t, transport.req, "expected the provider to issue a request")
	assert.NotContains(t, transport.req.URL.String(), token,
		"the web identity token was sent in the request URI")

	form, parseErr := url.ParseQuery(transport.body)
	require.NoError(t, parseErr)
	assert.Equal(t, "AssumeRoleWithWebIdentity", form.Get("Action"))
	assert.Equal(t, "2011-06-15", form.Get("Version"))
	assert.Equal(t, sessionName, form.Get("RoleSessionName"))
	assert.Equal(t, roleArn, form.Get("RoleArn"))
	assert.Equal(t, token, form.Get("WebIdentityToken"))
}
