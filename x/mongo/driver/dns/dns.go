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
)

// Errors returned by Resolver. Their messages are fixed, so a caller can report
// them without disclosing a host name or the contents of a DNS record. A
// returned error may wrap one of them with further detail; use errors.Is to
// match it.
var (
	// ErrSRVHostCount reports that a "mongodb+srv" URI named other than
	// exactly one host.
	ErrSRVHostCount = errors.New("URI with SRV must include one and only one hostname")

	// ErrSRVPort reports that a "mongodb+srv" URI host included a port.
	ErrSRVPort = errors.New("URI with srv must not include a port number")

	// ErrSRVDomainLevels reports that an SRV record target did not have more
	// domain levels than a URI host name with fewer than three levels.
	ErrSRVDomainLevels = errors.New("SRV record must have more domain levels than the URI host name")

	// ErrSRVDomainMismatch reports that an SRV record target does not share the
	// parent domain of the URI host name.
	ErrSRVDomainMismatch = errors.New("domain suffix from SRV record not matched input domain")

	// ErrMultipleTXTRecords reports that the URI host name has more than one TXT
	// record.
	ErrMultipleTXTRecords = errors.New("multiple records from TXT not supported")

	// ErrInvalidTXTRecord reports that a TXT record is not a list of key=value
	// pairs.
	ErrInvalidTXTRecord = errors.New("TXT record must contain only key=value pairs")

	// ErrTXTOptionNotAllowed reports that a TXT record specified an option other
	// than authSource, replicaSet, or loadBalanced.
	ErrTXTOptionNotAllowed = errors.New("TXT record may specify only the authSource, replicaSet, and loadBalanced options")
)

// potentialDNSIssuesURL documents DNS servers known to be incompatible with
// the Go resolver.
const potentialDNSIssuesURL = "https://pkg.go.dev/go.mongodb.org/mongo-driver/v2/mongo#hdr-Potential_DNS_Issues"

// unmarshalDNSMessageErr is the net.DNSError.Err reported for a DNS response
// the Go resolver cannot parse.
const unmarshalDNSMessageErr = "cannot unmarshal DNS message"

// IsUnmarshalDNSMessageError reports whether err is a DNS lookup failure caused
// by a response the Go resolver cannot parse, and returns the URL of the
// documentation that describes the known causes.
func IsUnmarshalDNSMessageError(err error) (string, bool) {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.Err == unmarshalDNSMessageErr {
		return potentialDNSIssuesURL, true
	}
	return "", false
}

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
		return nil, ErrSRVHostCount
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
		return nil, ErrMultipleTXTRecords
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
		return nil, ErrSRVPort
	}

	// default to "mongodb" as service name if not supplied
	if srvName == "" {
		srvName = "mongodb"
	}
	_, addresses, err := r.LookupSRV(srvName, "tcp", host)
	if url, ok := IsUnmarshalDNSMessageError(err); ok {
		return nil, fmt.Errorf("see %s: %w", url, err)
	} else if err != nil {
		return nil, err
	}

	trimmedHost := strings.TrimSuffix(host, ".")

	parsedHosts := make([]string, 0, len(addresses))
	for _, address := range addresses {
		trimmedAddressTarget := strings.TrimSuffix(address.Target, ".")
		err := validateSRVResult(trimmedAddressTarget, trimmedHost)
		if err != nil {
			if stopOnErr {
				return nil, err
			}
			continue
		}
		parsedHosts = append(parsedHosts, fmt.Sprintf("%s:%d", trimmedAddressTarget, address.Port))
	}
	return parsedHosts, nil
}

func validateSRVResult(recordFromSRV, inputHostName string) error {
	separatedInputDomain := strings.Split(strings.ToLower(inputHostName), ".")
	separatedRecord := strings.Split(strings.ToLower(recordFromSRV), ".")
	if l := len(separatedInputDomain); l < 3 && len(separatedRecord) <= l {
		return fmt.Errorf("%w: server record (%d levels) should have more domain levels than parent URI (%d levels)", ErrSRVDomainLevels, len(separatedRecord), l)
	}
	if len(separatedRecord) < len(separatedInputDomain) {
		return ErrSRVDomainMismatch
	}

	inputDomainSuffix := separatedInputDomain
	if len(inputDomainSuffix) > 2 {
		inputDomainSuffix = inputDomainSuffix[1:]
	}
	domainSuffixOffset := len(separatedRecord) - len(inputDomainSuffix)

	recordDomainSuffix := separatedRecord[domainSuffixOffset:]
	for ix, label := range inputDomainSuffix {
		if label != recordDomainSuffix[ix] {
			return ErrSRVDomainMismatch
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
			return ErrInvalidTXTRecord
		}
		key := strings.ToLower(kv[0])
		if _, ok := allowedTXTOptions[key]; !ok {
			return fmt.Errorf("%w: cannot specify option '%s' in TXT record", ErrTXTOptionNotAllowed, kv[0])
		}
	}
	return nil
}
