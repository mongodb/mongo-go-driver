// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package dns is intended for internal use only. It is made available to
// facilitate use cases that require access to internal MongoDB driver
// functionality and state. The API of this package is not stable and there is
// no backward compatibility guarantee.
//
// WARNING: THIS PACKAGE IS EXPERIMENTAL AND MAY BE MODIFIED OR REMOVED WITHOUT
// NOTICE! USE WITH EXTREME CAUTION!
package dns

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// Resolver resolves DNS records.
type Resolver struct {
	// Holds the functions to use for DNS lookups
	LookupSRV func(string, string, string) (string, []*net.SRV, error)
	LookupTXT func(string) ([]string, error)
}

// DefaultResolver is a Resolver that uses the default Resolver from the net package.
var DefaultResolver = &Resolver{net.LookupSRV, net.LookupTXT}

// ParseHostsOptions holds the options for ParseHosts. If neither AllowedHostsSuffix
// nor HostValidator is set, resolved host names are verified against the domain name derived
// from the query host.
type ParseHostsOptions struct {
	// SRVServiceName is the SRV service name to look up. It defaults to "mongodb" if empty.
	SRVServiceName string

	// AllowedHostsSuffix is the normalized domain name that every resolved host name
	// must be a subdomain of, replacing the domain name derived from the query host.
	// It must be normalized with NormalizeSRVAllowedHostsSuffix and does not include
	// a leading ".".
	AllowedHostsSuffix string

	// HostValidator replaces the default verification. A resolved host name is valid
	// if the validator returns true. The validator receives the normalized host name.
	// An error returned by the validator, or a panic, is reported as a failure and
	// the host is treated as invalid.
	HostValidator func(string) (bool, error)

	// StopOnErr causes ParseHosts to return an error as soon as a resolved host name
	// fails verification, rather than dropping that host name and continuing.
	StopOnErr bool
}

// ParseHosts uses the srv string and the provided options to get the hosts.
func (r *Resolver) ParseHosts(host string, opts ParseHostsOptions) ([]string, error) {
	parsedHosts := strings.Split(host, ",")

	if len(parsedHosts) != 1 {
		return nil, fmt.Errorf("URI with SRV must include one and only one hostname")
	}
	return r.fetchSeedlistFromSRV(parsedHosts[0], opts)
}

// GetConnectionArgsFromTXT gets the TXT record associated with the host and returns the connection arguments.
func (r *Resolver) GetConnectionArgsFromTXT(host string) ([]string, error) {
	var connectionArgsFromTXT []string

	// error ignored because not finding a TXT record should not be
	// considered an error.
	recordsFromTXT, _ := r.LookupTXT(host)

	// This is a temporary fix to get around bug https://github.com/golang/go/issues/21472.
	// It will currently incorrectly concatenate multiple TXT records to one
	// on windows.
	if runtime.GOOS == "windows" {
		recordsFromTXT = []string{strings.Join(recordsFromTXT, "")}
	}

	if len(recordsFromTXT) > 1 {
		return nil, errors.New("multiple records from TXT not supported")
	}
	if len(recordsFromTXT) > 0 {
		connectionArgsFromTXT = strings.FieldsFunc(recordsFromTXT[0], func(r rune) bool { return r == ';' || r == '&' })

		err := validateTXTResult(connectionArgsFromTXT)
		if err != nil {
			return nil, err
		}
	}

	return connectionArgsFromTXT, nil
}

func (r *Resolver) fetchSeedlistFromSRV(host string, opts ParseHostsOptions) ([]string, error) {
	var err error

	_, _, err = net.SplitHostPort(host)

	if err == nil {
		// we were able to successfully extract a port from the host,
		// but should not be able to when using SRV
		return nil, fmt.Errorf("URI with srv must not include a port number")
	}

	// default to "mongodb" as service name if not supplied
	srvName := opts.SRVServiceName
	if srvName == "" {
		srvName = "mongodb"
	}
	_, addresses, err := r.LookupSRV(srvName, "tcp", host)
	if err != nil && strings.Contains(err.Error(), "cannot unmarshal DNS message") {
		return nil, fmt.Errorf("see https://pkg.go.dev/go.mongodb.org/mongo-driver/mongo#hdr-Potential_DNS_Issues: %w", err)
	} else if err != nil {
		return nil, err
	}

	normalizedHost, err := normalizeHostname(host)
	if err != nil {
		return nil, fmt.Errorf("error normalizing SRV hostname %q: %w", host, err)
	}

	parsedHosts := make([]string, 0, len(addresses))
	for _, address := range addresses {
		normalizedTarget, err := normalizeHostname(address.Target)
		if err != nil {
			if opts.StopOnErr {
				return nil, fmt.Errorf("error normalizing SRV record target %q: %w", address.Target, err)
			}
			continue
		}
		err = validateSRVResult(normalizedTarget, normalizedHost, opts)
		if err != nil {
			if opts.StopOnErr {
				return nil, err
			}
			continue
		}
		parsedHosts = append(parsedHosts, fmt.Sprintf("%s:%d", normalizedTarget, address.Port))
	}
	return parsedHosts, nil
}

func normalizeHostname(host string) (string, error) {
	encoded, err := idna.ToASCII(strings.TrimSuffix(host, "."))
	if err != nil {
		return "", err
	}
	return strings.ToLower(encoded), nil
}

// NormalizeSRVAllowedHostsSuffix applies the normalization and validation the
// Initial DNS Seedlist Discovery specification requires of a srvAllowedHostsSuffix
// value, and returns the normalized form without a leading ".".
func NormalizeSRVAllowedHostsSuffix(value string) (string, error) {
	stripped := strings.Trim(value, ".")
	if stripped == "" {
		return "", fmt.Errorf("srvAllowedHostsSuffix value %q must not be empty", value)
	}

	suffix, err := normalizeHostname(stripped)
	if err != nil {
		return "", fmt.Errorf("invalid srvAllowedHostsSuffix value %q: %w", value, err)
	}

	_, isReserved := map[string]struct{}{
		// RFC 6761 special use names.
		"test":      {},
		"localhost": {},
		"invalid":   {},
		"example":   {},
		// RFC 6762 multicast DNS.
		"local": {},
		// Reserved by ICANN for private use.
		"internal": {},
		// Not officially reserved by ICANN.
		"corp": {},
		"home": {},
		"mail": {},
	}[suffix]

	if !strings.Contains(suffix, ".") && !isReserved {
		return "", fmt.Errorf(
			"srvAllowedHostsSuffix value %q must contain at least two '.' separated labels", value,
		)
	}

	if !isReserved && isPublicSuffix(suffix) {
		return "", fmt.Errorf("srvAllowedHostsSuffix value %q is a public suffix", value)
	}

	return suffix, nil
}

func isPublicSuffix(domain string) bool {
	if domain == "" {
		return false
	}
	suffix, _ := publicsuffix.PublicSuffix(domain)
	return suffix == domain
}

// HostValidatorError reports that the user-supplied host validator failed, instead of
// rejecting the host: it returned an error or it panicked. The message holds only the
// host name that was resolved and what the validator reported, never the URI, so callers
// can pass it on to users.
type HostValidatorError struct {
	// Host is the normalized host name the validator was called with.
	Host string
	// Err is the error returned by the validator. It is nil if the validator panicked.
	Err error
	// Panic is the value the validator panicked with, if Panicked is true.
	Panic any
	// Panicked reports whether the validator panicked.
	Panicked bool
}

// Error implements the error interface.
func (e *HostValidatorError) Error() string {
	if e.Panicked {
		if e.Panic == nil {
			return fmt.Sprintf("srvHostValidator panicked while validating host %q: panic(nil)", e.Host)
		}

		return fmt.Sprintf("srvHostValidator panicked while validating host %q: %v", e.Host, e.Panic)
	}

	return fmt.Sprintf("srvHostValidator returned an error while validating host %q: %v", e.Host, e.Err)
}

// Unwrap returns the error returned by the validator, so errors.Is and errors.As reach it.
func (e *HostValidatorError) Unwrap() error {
	return e.Err
}

func validateSRVResult(recordFromSRV, inputHostName string, opts ParseHostsOptions) (err error) {
	if opts.HostValidator != nil {
		// A panic in the user-supplied validator is converted into an error, so that a faulty
		// validator is reported instead of unwinding through the SRV polling goroutine, which
		// would silently end polling.
		//
		// Track whether the validator returned instead of testing recover() != nil: recover
		// returns nil for panic(nil) when GODEBUG=panicnil=1 or the main module declares Go 1.20
		// or older, and such a panic would be reported as a rejection.
		returned := false
		defer func() {
			if returned {
				return
			}

			err = &HostValidatorError{Host: recordFromSRV, Panic: recover(), Panicked: true}
		}()

		valid, validatorErr := opts.HostValidator(recordFromSRV)
		returned = true
		if validatorErr != nil {
			return &HostValidatorError{Host: recordFromSRV, Err: validatorErr}
		}
		if !valid {
			return fmt.Errorf("host %q was rejected by the srvHostValidator", recordFromSRV)
		}
		return nil
	}

	if opts.AllowedHostsSuffix != "" {
		if !strings.HasSuffix(recordFromSRV, "."+opts.AllowedHostsSuffix) {
			return fmt.Errorf("host %q is not a subdomain of srvAllowedHostsSuffix %q",
				recordFromSRV, opts.AllowedHostsSuffix)
		}
		return nil
	}

	separatedInputDomain := strings.Split(inputHostName, ".")
	separatedRecord := strings.Split(recordFromSRV, ".")
	if l := len(separatedInputDomain); l < 3 && len(separatedRecord) <= l {
		return fmt.Errorf("server record (%d levels) should have more domain levels than parent URI (%d levels)", len(separatedRecord), l)
	}
	if len(separatedRecord) < len(separatedInputDomain) {
		return errors.New("domain suffix from SRV record not matched input domain")
	}

	inputDomainSuffix := separatedInputDomain
	if len(inputDomainSuffix) > 2 {
		inputDomainSuffix = inputDomainSuffix[1:]
	}
	domainSuffixOffset := len(separatedRecord) - len(inputDomainSuffix)

	recordDomainSuffix := separatedRecord[domainSuffixOffset:]
	for ix, label := range inputDomainSuffix {
		if label != recordDomainSuffix[ix] {
			return errors.New("domain suffix from SRV record not matched input domain")
		}
	}
	return nil
}

var allowedTXTOptions = map[string]struct{}{
	"authsource":   {},
	"replicaset":   {},
	"loadbalanced": {},
}

func validateTXTResult(paramsFromTXT []string) error {
	for _, param := range paramsFromTXT {
		kv := strings.SplitN(param, "=", 2)
		if len(kv) != 2 {
			return errors.New("invalid TXT record")
		}
		key := strings.ToLower(kv[0])
		if _, ok := allowedTXTOptions[key]; !ok {
			return fmt.Errorf("cannot specify option '%s' in TXT record", kv[0])
		}
	}
	return nil
}
