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
)

// Resolver resolves DNS records.
type Resolver struct {
	// Holds the functions to use for DNS lookups
	LookupSRV func(string, string, string) (string, []*net.SRV, error)
	LookupTXT func(string) ([]string, error)
}

// DefaultResolver is a Resolver that uses the default Resolver from the net package.
var DefaultResolver = &Resolver{net.LookupSRV, net.LookupTXT}

// ParseHosts uses the srv string and service name to get the hosts.
func (r *Resolver) ParseHosts(host string, srvName string, stopOnErr bool) ([]string, error) {
	parsedHosts := strings.Split(host, ",")

	if len(parsedHosts) != 1 {
		return nil, fmt.Errorf("URI with SRV must include one and only one hostname")
	}
	return r.fetchSeedlistFromSRV(parsedHosts[0], srvName, stopOnErr)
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

func (r *Resolver) fetchSeedlistFromSRV(host string, srvName string, stopOnErr bool) ([]string, error) {
	var err error

	_, _, err = net.SplitHostPort(host)

	if err == nil {
		// we were able to successfully extract a port from the host,
		// but should not be able to when using SRV
		return nil, fmt.Errorf("URI with srv must not include a port number")
	}

	// default to "mongodb" as service name if not supplied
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
		return nil, fmt.Errorf("invalid SRV hostname %q: %w", host, err)
	}

	parsedHosts := make([]string, 0, len(addresses))
	for _, address := range addresses {
		normalizedTarget, err := normalizeHostname(address.Target)
		if err == nil {
			err = validateSRVResult(normalizedTarget, normalizedHost)
		}
		if err == nil {
			err = validateHostnameLabels(normalizedTarget)
		}
		if err != nil {
			if stopOnErr {
				return nil, err
			}
			continue
		}
		// The normalized, validated target is used exactly as-is for the seed.
		// It must not be percent-decoded or otherwise re-parsed later.
		parsedHosts = append(parsedHosts, fmt.Sprintf("%s:%d", normalizedTarget, address.Port))
	}
	return parsedHosts, nil
}

// idnaProfile converts hostnames to their A-label (Punycode) form. It uses
// UTS #46 non-transitional processing with the mapping used for lookups, like
// idna.Lookup, except for two checks that would reject hostnames the hostname
// label requirement allows:
//
//   - StrictDomainName (the UTS #46 UseSTD3ASCIIRules flag) rejects "_", which
//     the label requirement allows. Turning it off also lets other disallowed
//     ASCII characters (such as "[" or ",") through, either as-is or as the
//     result of mapping a lookalike such as U+FF3B FULLWIDTH LEFT SQUARE
//     BRACKET, so validateHostnameLabels rejects them with a single error.
//   - CheckHyphens rejects leading and trailing hyphens and "--" in the third
//     and fourth positions. The label requirement deliberately applies no
//     hyphen rules.
//
// VerifyDNSLength is left off (the default), so empty labels and long names
// are left to validateHostnameLabels, which applies no length limits.
var idnaProfile = idna.New(
	idna.MapForLookup(),
	idna.BidiRule(),
	idna.Transitional(false),
	idna.StrictDomainName(false),
	idna.CheckHyphens(false),
)

// normalizeHostname normalizes a hostname before SRV validation, as required by
// the Initial DNS Seedlist Discovery spec:
//
//  1. A single trailing "." is stripped, if there is one.
//  2. The hostname is converted to its A-label (Punycode) form.
//  3. The hostname is lowercased using ASCII case folding.
//
// It returns an error if the hostname can't be converted to an A-label.
func normalizeHostname(h string) (string, error) {
	h = strings.TrimSuffix(h, ".")

	aLabel, err := idnaProfile.ToASCII(h)
	if err != nil {
		return "", fmt.Errorf("error converting %q to A-label form: %w", h, err)
	}

	// ToASCII returns only ASCII characters, and UTS #46 mapping already
	// lowercases them. strings.ToLower makes the ASCII case folding of step 3
	// explicit, and on ASCII input it is exactly ASCII case folding.
	return strings.ToLower(aLabel), nil
}

// hostnameLabelChars is the set of characters allowed in a hostname label.
const hostnameLabelChars = "abcdefghijklmnopqrstuvwxyz" +
	"ABCDEFGHIJKLMNOPQRSTUVWXYZ" +
	"0123456789" +
	"-_"

// validateHostnameLabels enforces the SRV hostname label requirement: every
// "." separated label MUST be non-empty and contain only ASCII letters, digits,
// hyphen and underscore. An allowlist is used so that unforeseen delimiters
// (such as "[", ",", "/", "%" or NUL) cannot cause a validated hostname to be
// interpreted as a different host by later parsing.
func validateHostnameLabels(h string) error {
	for label := range strings.SplitSeq(h, ".") {
		if label == "" {
			return fmt.Errorf("server record %q contains an empty label", h)
		}
		// Invalid UTF-8 decodes to utf8.RuneError, which is not in the allowed
		// set, so it is rejected too.
		if i := strings.IndexFunc(label, func(r rune) bool {
			return !strings.ContainsRune(hostnameLabelChars, r)
		}); i >= 0 {
			return fmt.Errorf("server record %q contains invalid character %q in label %q", h, label[i], label)
		}
	}
	return nil
}

func validateSRVResult(recordFromSRV, inputHostName string) error {
	separatedInputDomain := strings.Split(strings.ToLower(inputHostName), ".")
	separatedRecord := strings.Split(strings.ToLower(recordFromSRV), ".")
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
