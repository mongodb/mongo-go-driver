// Copyright (C) MongoDB, Inc. 2017-present.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package connstring is intended for internal use only. It is made available to
// facilitate use cases that require access to internal MongoDB driver
// functionality and state. The API of this package is not stable and there is
// no backward compatibility guarantee.
//
// WARNING: THIS PACKAGE IS EXPERIMENTAL AND MAY BE MODIFIED OR REMOVED WITHOUT
// NOTICE! USE WITH EXTREME CAUTION!
package connstring

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/internal/randutil"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/auth"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/dns"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/wiremessage"
)

const (
	// ServerMonitoringModeAuto indicates that the client will behave like "poll"
	// mode when running on a FaaS (Function as a Service) platform, or like
	// "stream" mode otherwise. The client detects its execution environment by
	// following the rules for generating the "client.env" handshake metadata field
	// as specified in the MongoDB Handshake specification. This is the default
	// mode.
	ServerMonitoringModeAuto = "auto"

	// ServerMonitoringModePoll indicates that the client will periodically check
	// the server using a hello or legacy hello command and then sleep for
	// heartbeatFrequencyMS milliseconds before running another check.
	ServerMonitoringModePoll = "poll"

	// ServerMonitoringModeStream indicates that the client will use a streaming
	// protocol when the server supports it. The streaming protocol optimally
	// reduces the time it takes for a client to discover server state changes.
	ServerMonitoringModeStream = "stream"
)

var (
	// ErrLoadBalancedWithMultipleHosts is returned when loadBalanced=true is
	// specified in a URI with multiple hosts.
	ErrLoadBalancedWithMultipleHosts = errors.New(
		"loadBalanced cannot be set to true if multiple hosts are specified")

	// ErrLoadBalancedWithReplicaSet is returned when loadBalanced=true is
	// specified in a URI with the replicaSet option.
	ErrLoadBalancedWithReplicaSet = errors.New(
		"loadBalanced cannot be set to true if a replica set name is specified")

	// ErrLoadBalancedWithDirectConnection is returned when loadBalanced=true is
	// specified in a URI with the directConnection option.
	ErrLoadBalancedWithDirectConnection = errors.New(
		"loadBalanced cannot be set to true if the direct connection option is specified")

	// ErrSRVMaxHostsWithReplicaSet is returned when srvMaxHosts > 0 is
	// specified in a URI with the replicaSet option.
	ErrSRVMaxHostsWithReplicaSet = errors.New(
		"srvMaxHosts cannot be a positive value if a replica set name is specified")

	// ErrSRVAllowedHostsSuffixWithHostValidator is returned when both the
	// srvAllowedHostsSuffix and the srvHostValidator options are specified. The
	// two options are mutually exclusive.
	ErrSRVAllowedHostsSuffixWithHostValidator = errors.New(
		"srvAllowedHostsSuffix cannot be used with srvHostValidator")

	// ErrSRVAllowedHostsSuffixWithNonSRVURI is returned when the
	// srvAllowedHostsSuffix option is specified with a non-SRV URI. SRV host
	// validation only applies to SRV URIs.
	ErrSRVAllowedHostsSuffixWithNonSRVURI = errors.New(
		"srvAllowedHostsSuffix can only be used with an SRV URI",
	)

	// ErrSRVAllowedHostsSuffixAfterApplyURI is returned when the
	// srvAllowedHostsSuffix option differs from the value the URI's SRV records
	// were resolved with. The option must be set before the URI is applied for
	// it to apply to initial SRV discovery.
	ErrSRVAllowedHostsSuffixAfterApplyURI = errors.New(
		"srvAllowedHostsSuffix must be set before ApplyURI to apply to initial SRV discovery",
	)

	// ErrSRVHostValidatorAfterApplyURI is returned when the srvHostValidator
	// option was set after the URI was applied. The option must be set before
	// the URI is applied for it to apply to initial SRV discovery.
	ErrSRVHostValidatorAfterApplyURI = errors.New(
		"srvHostValidator must be set before ApplyURI to apply to initial SRV discovery",
	)

	// ErrSRVHostValidatorWithNonSRVURI is returned when the srvHostValidator
	// option is specified with a non-SRV URI. SRV host validation only applies to
	// SRV URIs.
	ErrSRVHostValidatorWithNonSRVURI = errors.New(
		"srvHostValidator can only be used with an SRV URI",
	)

	// ErrSRVMaxHostsWithLoadBalanced is returned when srvMaxHosts > 0 is
	// specified in a URI with loadBalanced=true.
	ErrSRVMaxHostsWithLoadBalanced = errors.New(
		"srvMaxHosts cannot be a positive value if loadBalanced is set to true")
)

// random is a package-global pseudo-random number generator.
var random = randutil.NewLockedRand()

// ParseOptions holds optional settings for Parse and ParseAndValidate.
type ParseOptions struct {
	// SRVAllowedHostsSuffix specifies the DNS hostname suffix used to verify
	// resolved SRV host names. It is used only when the URI does not itself
	// specify the "srvAllowedHostsSuffix" option.
	SRVAllowedHostsSuffix *string

	// SRVHostValidator replaces the default verification of resolved SRV host
	// names with the given callback. It must not be set at the same time as
	// SRVAllowedHostsSuffix, nor when the URI specifies the
	// "srvAllowedHostsSuffix" option. If the callback returns an error or
	// panics, parsing fails with an error that wraps a *dns.HostValidatorError.
	SRVHostValidator func(string) (bool, error)
}

// ParseAndValidate parses the provided URI into a ConnString object.
// It check that all values are valid.
func ParseAndValidate(s string) (*ConnString, error) {
	return ParseAndValidateWithOptions(s, ParseOptions{})
}

// ParseAndValidateWithOptions parses the provided URI into a ConnString object,
// applying the given options, and checks that all values are valid.
func ParseAndValidateWithOptions(s string, opts ParseOptions) (*ConnString, error) {
	connStr, err := ParseWithOptions(s, opts)
	if err != nil {
		return nil, err
	}
	err = connStr.Validate()
	if err != nil {
		return nil, fmt.Errorf("error validating uri: %w", err)
	}
	return connStr, nil
}

// Errors returned by Parse. A returned error wraps one of these, possibly with
// a fixed description of the failure, so use errors.Is to match it. No error
// returned by Parse includes any part of the connection string.
var (
	// ErrInvalidOption reports that a URI option failed to parse. The message
	// may name a known option by its canonical spelling and describe the
	// failure; it never includes an option value or an unknown option key.
	ErrInvalidOption = errors.New("error parsing uri: invalid option")

	// ErrInvalidPercentEncoding reports that the URI contains an invalid
	// percent-encoding sequence. The message may name the component that
	// contains it.
	ErrInvalidPercentEncoding = errors.New("error parsing uri: invalid percent-encoding")

	// ErrInvalidConnString reports that the URI is malformed. The message may
	// describe the malformation. It is also returned, without a description, for
	// any failure that Parse does not otherwise classify.
	ErrInvalidConnString = errors.New("error parsing uri: invalid connection string")
)

// Parse parses the provided URI into a ConnString object
// but does not check that all values are valid. Use `ConnString.Validate()`
// to run the validation checks separately.
//
// For a "mongodb+srv" URI, Parse also looks up the SRV and TXT records of the
// host. A failed SRV lookup is reported as an error that wraps a
// *net.DNSError with its Name cleared, and does not wrap ErrInvalidConnString.
// An invalid SRV or TXT record is reported as an error that wraps one of the
// errors defined in the dns package.
func Parse(s string) (*ConnString, error) {
	return ParseWithOptions(s, ParseOptions{})
}

// ParseWithOptions parses the provided URI into a ConnString object, applying the
// given options, but does not check that all values are valid. Use
// `ConnString.Validate()` to run the validation checks separately.
//
// It reports errors as Parse does. In addition, if opts.SRVHostValidator
// returns an error or panics, the error wraps ErrInvalidConnString and a
// *dns.HostValidatorError.
func ParseWithOptions(s string, opts ParseOptions) (*ConnString, error) {
	return parseWithResolver(dns.DefaultResolver, s, opts)
}

func parseWithResolver(resolver *dns.Resolver, s string, opts ParseOptions) (*ConnString, error) {
	p := parser{dnsResolver: resolver, parseOpts: opts}
	connStr, err := p.parse(s)
	if err != nil {
		return nil, sanitizeParseError(err)
	}
	return connStr, nil
}

// sanitizeParseError converts an error from parser.parse into one that is safe
// to report. The error from parser.parse may quote a component of the
// connection string, which may carry credentials, so its message is never
// used. Each case builds its message from fixed text, the canonical names in
// reportableOptionKeys, the errors defined in the dns package, or resolver
// output that cannot contain connection string text. An error that matches no
// case is reported as ErrInvalidConnString.
func sanitizeParseError(err error) error {
	var (
		validatorErr *dns.HostValidatorError
		dnsErr       *net.DNSError
		optErr       optionError
		encErr       encodingError
		parseErr     parseError
		escapeErr    url.EscapeError
	)
	srvUsageErr := firstMatch(err,
		dns.ErrSRVHostCount,
		dns.ErrSRVPort,
		dns.ErrInvalidSRVHostname,
		ErrSRVHostValidatorWithNonSRVURI,
		ErrSRVAllowedHostsSuffixWithNonSRVURI,
		ErrSRVAllowedHostsSuffixWithHostValidator)
	dnsRecordErr := firstMatch(err,
		dns.ErrSRVDomainLevels,
		dns.ErrSRVDomainMismatch,
		dns.ErrInvalidSRVTarget,
		dns.ErrSRVTargetRejected,
		dns.ErrSRVTargetNotAllowed,
		dns.ErrMultipleTXTRecords,
		dns.ErrInvalidTXTRecord,
		dns.ErrTXTOptionNotAllowed)

	switch {
	case errors.As(err, &validatorErr):
		// The message holds no part of the connection string, only the host
		// name that DNS returned and what the validator reported. This case
		// comes first because the validator's error may wrap any other error,
		// such as a *net.DNSError.
		return fmt.Errorf("%w: %w", ErrInvalidConnString, validatorErr)
	case errors.As(err, &dnsErr):
		return newDNSLookupError(dnsErr)
	case srvUsageErr != nil:
		return fmt.Errorf("%w: %w", ErrInvalidConnString, srvUsageErr)
	case dnsRecordErr != nil:
		return fmt.Errorf("error parsing uri: %w", dnsRecordErr)
	case errors.As(err, &optErr):
		// optErr.key is the raw key from the connection string, so report it
		// only by its canonical spelling in reportableOptionKeys, and never
		// return optErr itself.
		name, named := reportableOptionKeys[optErr.key]
		switch {
		case optErr.reason == "" && !named:
			return ErrInvalidOption
		case optErr.reason == "":
			return fmt.Errorf("%w %q", ErrInvalidOption, name)
		case !named:
			return fmt.Errorf("%w: %s", ErrInvalidOption, optErr.reason)
		default:
			return fmt.Errorf("%w %q: %s", ErrInvalidOption, name, optErr.reason)
		}
	case errors.As(err, &encErr):
		return fmt.Errorf("%w in %s", ErrInvalidPercentEncoding, encErr.component)
	case errors.As(err, &parseErr):
		return fmt.Errorf("%w: %s", ErrInvalidConnString, parseErr.reason)
	case errors.As(err, &escapeErr):
		return ErrInvalidPercentEncoding
	default:
		return ErrInvalidConnString
	}
}

// firstMatch returns the first of targets that err matches, or nil.
func firstMatch(err error, targets ...error) error {
	for _, target := range targets {
		if errors.Is(err, target) {
			return target
		}
	}
	return nil
}

// dnsLookupError reports a failed SRV lookup without the queried name.
type dnsLookupError struct {
	// err holds only the fields of the resolver's *net.DNSError that cannot
	// contain connection string text.
	err    *net.DNSError
	docURL string
}

func newDNSLookupError(dnsErr *net.DNSError) *dnsLookupError {
	docURL, _ := dns.IsUnmarshalDNSMessageError(dnsErr)
	return &dnsLookupError{
		err: &net.DNSError{
			Err:         dnsErr.Err,
			Server:      dnsErr.Server,
			IsTimeout:   dnsErr.IsTimeout,
			IsTemporary: dnsErr.IsTemporary,
			IsNotFound:  dnsErr.IsNotFound,
		},
		docURL: docURL,
	}
}

func (e *dnsLookupError) Error() string {
	var b strings.Builder
	b.WriteString("error parsing uri: SRV lookup failed")
	if e.err.Server != "" {
		b.WriteString(" on ")
		b.WriteString(e.err.Server)
	}
	b.WriteString(": ")
	b.WriteString(e.err.Err)
	if e.docURL != "" {
		b.WriteString(" (see ")
		b.WriteString(e.docURL)
		b.WriteString(")")
	}
	return b.String()
}

func (e *dnsLookupError) Unwrap() error { return e.err }

// hostSyntaxReasons maps the net.AddrError reasons that net.SplitHostPort
// reports to the corresponding parse failure description.
var hostSyntaxReasons = map[string]string{
	"missing ']' in address":     "invalid host: missing ']' in address",
	"too many colons in address": "invalid host: too many colons in address",
	"unexpected '[' in address":  "invalid host: unexpected '[' in address",
	"unexpected ']' in address":  "invalid host: unexpected ']' in address",
}

// parseError reports that a connection string is malformed.
type parseError struct {
	// reason describes the failure. Parse reports it verbatim, so it must be
	// a string literal or a hostSyntaxReasons value, never built from the
	// connection string.
	reason string
}

func (e parseError) Error() string { return e.reason }

// encodingError reports an invalid percent-encoding sequence in a component of
// a connection string.
type encodingError struct {
	// component names the part of the connection string that is invalid, such
	// as "username" or "host". Parse reports it verbatim, so it must be a
	// string literal, never built from the connection string.
	component string
}

func (e encodingError) Error() string { return "invalid percent-encoding in " + e.component }

// optionError reports that a URI option failed to parse.
type optionError struct {
	// key is the lowercased option key as given in the connection string, or
	// "" if it could not be determined. It may be unknown or sensitive, so it
	// is reported only through reportableOptionKeys.
	key string

	// reason describes the failure. Parse reports it verbatim, so it must be
	// a string literal, never built from the connection string.
	reason string
}

func (e optionError) Error() string {
	if e.reason == "" {
		return "invalid option"
	}
	return "invalid option: " + e.reason
}

// asOptionError returns err if it is an optionError, and an optionError for an
// unidentified option otherwise.
func asOptionError(err error) error {
	var optErr optionError
	if errors.As(err, &optErr) {
		return optErr
	}
	return optionError{}
}

// reportableOptionKeys maps the lowercased key of each URI option that a
// diagnostic may name to its canonical spelling.
//
// A key that is not listed is treated as sensitive and is never reported. When
// adding a URI option, list its keys here only once it is certain that the key
// itself discloses nothing. An option's value is never reported either way.
var reportableOptionKeys = map[string]string{
	"appname":                              "appName",
	"authmechanism":                        "authMechanism",
	"authmechanismproperties":              "authMechanismProperties",
	"authsource":                           "authSource",
	"compressors":                          "compressors",
	"connect":                              "connect",
	"connecttimeoutms":                     "connectTimeoutMS",
	"directconnection":                     "directConnection",
	"enableoverloadretargeting":            "enableOverloadRetargeting",
	"heartbeatfrequencyms":                 "heartbeatFrequencyMS",
	"heartbeatintervalms":                  "heartbeatIntervalMS",
	"journal":                              "journal",
	"loadbalanced":                         "loadBalanced",
	"localthresholdms":                     "localThresholdMS",
	"maxadaptiveretries":                   "maxAdaptiveRetries",
	"maxconnecting":                        "maxConnecting",
	"maxidletimems":                        "maxIdleTimeMS",
	"maxpoolsize":                          "maxPoolSize",
	"maxstaleness":                         "maxStaleness",
	"maxstalenessseconds":                  "maxStalenessSeconds",
	"minpoolsize":                          "minPoolSize",
	"readconcernlevel":                     "readConcernLevel",
	"readpreference":                       "readPreference",
	"readpreferencetags":                   "readPreferenceTags",
	"replicaset":                           "replicaSet",
	"retryreads":                           "retryReads",
	"retrywrites":                          "retryWrites",
	"servermonitoringmode":                 "serverMonitoringMode",
	"serverselectiontimeoutms":             "serverSelectionTimeoutMS",
	"sockettimeoutms":                      "socketTimeoutMS",
	"srvallowedhostssuffix":                "srvAllowedHostsSuffix",
	"srvmaxhosts":                          "srvMaxHosts",
	"srvservicename":                       "srvServiceName",
	"ssl":                                  "ssl",
	"sslcertificateauthorityfile":          "sslCertificateAuthorityFile",
	"sslclientcertificatekeyfile":          "sslClientCertificateKeyFile",
	"sslclientcertificatekeypassword":      "sslClientCertificateKeyPassword",
	"sslinsecure":                          "sslInsecure",
	"timeoutms":                            "timeoutMS",
	"tls":                                  "tls",
	"tlscafile":                            "tlsCAFile",
	"tlscertificatefile":                   "tlsCertificateFile",
	"tlscertificatekeyfile":                "tlsCertificateKeyFile",
	"tlscertificatekeyfilepassword":        "tlsCertificateKeyFilePassword",
	"tlsdisablecertificaterevocationcheck": "tlsDisableCertificateRevocationCheck",
	"tlsdisableocspendpointcheck":          "tlsDisableOCSPEndpointCheck",
	"tlsinsecure":                          "tlsInsecure",
	"tlsprivatekeyfile":                    "tlsPrivateKeyFile",
	"w":                                    "w",
	"zlibcompressionlevel":                 "zlibCompressionLevel",
	"zstdcompressionlevel":                 "zstdCompressionLevel",
}

// reportableAuthMechanismProperties lists the authMechanismProperties keys that
// a diagnostic may name. A key that is not listed is treated as sensitive and
// is never reported.
//
// The list is intentionally flat, listing all reportable auth mechanism
// properties for any auth mechanism. As a result, a reportable auth mechanism
// property is not necessarily valid. For example, "ALLOWED_HOSTS" for auth
// mechanism "MONGODB-AWS" is reportable but not valid.
var reportableAuthMechanismProperties = map[string]struct{}{
	"ALLOWED_HOSTS":          {},
	"AWS_SESSION_TOKEN":      {},
	"CANONICALIZE_HOST_NAME": {},
	"ENVIRONMENT":            {},
	"SERVICE_HOST":           {},
	"SERVICE_NAME":           {},
	"SERVICE_REALM":          {},
	"TOKEN_RESOURCE":         {},
}

// IsReportableAuthMechanismProperty reports whether name is an
// authMechanismProperties key known to the driver, which a diagnostic may
// therefore name. A diagnostic must never include the value of a property.
func IsReportableAuthMechanismProperty(name string) bool {
	_, ok := reportableAuthMechanismProperties[name]
	return ok
}

// ConnString represents a connection string to mongodb.
type ConnString struct {
	Original                                string
	AppName                                 string
	AuthMechanism                           string
	AuthMechanismProperties                 map[string]string
	AuthMechanismPropertiesSet              bool
	AuthSource                              string
	AuthSourceSet                           bool
	Compressors                             []string
	Connect                                 ConnectMode
	ConnectSet                              bool
	DirectConnection                        bool
	DirectConnectionSet                     bool
	ConnectTimeout                          time.Duration
	ConnectTimeoutSet                       bool
	Database                                string
	HeartbeatInterval                       time.Duration
	HeartbeatIntervalSet                    bool
	Hosts                                   []string
	J                                       bool
	JSet                                    bool
	LoadBalanced                            bool
	LoadBalancedSet                         bool
	LocalThreshold                          time.Duration
	LocalThresholdSet                       bool
	MaxConnIdleTime                         time.Duration
	MaxConnIdleTimeSet                      bool
	MaxPoolSize                             uint64
	MaxPoolSizeSet                          bool
	MinPoolSize                             uint64
	MinPoolSizeSet                          bool
	MaxConnecting                           uint64
	MaxConnectingSet                        bool
	Password                                string
	PasswordSet                             bool
	RawHosts                                []string
	ReadConcernLevel                        string
	ReadPreference                          string
	ReadPreferenceTagSets                   []map[string]string
	RetryWrites                             bool
	RetryWritesSet                          bool
	RetryReads                              bool
	RetryReadsSet                           bool
	MaxAdaptiveRetries                      uint
	MaxAdaptiveRetriesSet                   bool
	EnableOverloadRetargeting               bool
	EnableOverloadRetargetingSet            bool
	MaxStaleness                            time.Duration
	MaxStalenessSet                         bool
	ReplicaSet                              string
	Scheme                                  string
	ServerMonitoringMode                    string
	ServerSelectionTimeout                  time.Duration
	ServerSelectionTimeoutSet               bool
	SocketTimeout                           time.Duration
	SocketTimeoutSet                        bool
	SRVMaxHosts                             int
	SRVServiceName                          string
	SRVAllowedHostsSuffix                   string
	SSL                                     bool
	SSLSet                                  bool
	SSLClientCertificateKeyFile             string
	SSLClientCertificateKeyFileSet          bool
	SSLClientCertificateKeyPassword         func() string
	SSLClientCertificateKeyPasswordSet      bool
	SSLCertificateFile                      string
	SSLCertificateFileSet                   bool
	SSLPrivateKeyFile                       string
	SSLPrivateKeyFileSet                    bool
	SSLInsecure                             bool
	SSLInsecureSet                          bool
	SSLCaFile                               string
	SSLCaFileSet                            bool
	SSLDisableCertificateRevocationCheck    bool
	SSLDisableCertificateRevocationCheckSet bool
	SSLDisableOCSPEndpointCheck             bool
	SSLDisableOCSPEndpointCheckSet          bool
	Timeout                                 time.Duration
	TimeoutSet                              bool
	WString                                 string
	WNumber                                 int
	WNumberSet                              bool
	Username                                string
	UsernameSet                             bool
	ZlibLevel                               int
	ZlibLevelSet                            bool
	ZstdLevel                               int
	ZstdLevelSet                            bool

	Options        map[string][]string
	UnknownOptions map[string][]string

	// UnknownOptionOffsets contains the zero-based byte offset of the first
	// occurrence of each unknown option in the original URI query, excluding
	// the leading '?'. Offsets are listed in query order, and option names are
	// compared case-insensitively.
	UnknownOptionOffsets []int
}

func (u *ConnString) String() string {
	return u.Original
}

// HasAuthParameters returns true if this ConnString has any authentication parameters set and therefore represents
// a request for authentication.
func (u *ConnString) HasAuthParameters() bool {
	// Check all auth parameters except for AuthSource because an auth source without other credentials is semantically
	// valid and must not be interpreted as a request for authentication.
	return u.AuthMechanism != "" || u.AuthMechanismProperties != nil || u.UsernameSet || u.PasswordSet
}

// Validate checks that the Auth and SSL parameters are valid values.
func (u *ConnString) Validate() error {
	var err error

	if err = u.validateAuth(); err != nil {
		return err
	}

	if err = u.validateSSL(); err != nil {
		return err
	}

	// Check for invalid write concern (i.e. w=0 and j=true)
	if u.WNumberSet && u.WNumber == 0 && u.JSet && u.J {
		return errors.New("a write concern cannot have both w=0 and j=true")
	}

	// Check for invalid use of direct connections.
	if (u.ConnectSet && u.Connect == SingleConnect) ||
		(u.DirectConnectionSet && u.DirectConnection) {
		if len(u.Hosts) > 1 {
			return errors.New("a direct connection cannot be made if multiple hosts are specified")
		}
		if u.Scheme == SchemeMongoDBSRV {
			return errors.New("a direct connection cannot be made if an SRV URI is used")
		}
		if u.LoadBalancedSet && u.LoadBalanced {
			return ErrLoadBalancedWithDirectConnection
		}
	}

	// Validation for load-balanced mode.
	if u.LoadBalancedSet && u.LoadBalanced {
		if len(u.Hosts) > 1 {
			return ErrLoadBalancedWithMultipleHosts
		}
		if u.ReplicaSet != "" {
			return ErrLoadBalancedWithReplicaSet
		}
	}

	// Check for invalid use of SRVMaxHosts.
	if u.SRVMaxHosts > 0 {
		if u.ReplicaSet != "" {
			return ErrSRVMaxHostsWithReplicaSet
		}
		if u.LoadBalanced {
			return ErrSRVMaxHostsWithLoadBalanced
		}
	}

	// Check for OIDC auth mechanism properties that cannot be set in the ConnString.
	if u.AuthMechanism == auth.MongoDBOIDC {
		if _, ok := u.AuthMechanismProperties[auth.AllowedHostsProp]; ok {
			return fmt.Errorf(
				"ALLOWED_HOSTS cannot be specified in the URI connection string for the %q auth mechanism, it must be specified through the ClientOptions directly",
				auth.MongoDBOIDC,
			)
		}
	}

	return nil
}

func (u *ConnString) setDefaultAuthParams(dbName string) error {
	// We do this check here rather than in validateAuth because this function is called as part of parsing and sets
	// the value of AuthSource if authentication is enabled.
	if u.AuthSourceSet && u.AuthSource == "" {
		return optionError{key: "authsource", reason: "must not be empty"}
	}

	switch strings.ToLower(u.AuthMechanism) {
	case "plain":
		if u.AuthSource == "" {
			u.AuthSource = dbName
			if u.AuthSource == "" {
				u.AuthSource = "$external"
			}
		}
	case "gssapi":
		if u.AuthMechanismProperties == nil {
			u.AuthMechanismProperties = map[string]string{
				"SERVICE_NAME": "mongodb",
			}
		} else if v, ok := u.AuthMechanismProperties["SERVICE_NAME"]; !ok || v == "" {
			u.AuthMechanismProperties["SERVICE_NAME"] = "mongodb"
		}
		fallthrough
	case "mongodb-aws", "mongodb-x509", "mongodb-oidc":
		if u.AuthSource == "" {
			u.AuthSource = "$external"
		} else if u.AuthSource != "$external" {
			return optionError{key: "authsource", reason: `must be "$external" for the specified auth mechanism`}
		}
	case "scram-sha-1":
		fallthrough
	case "scram-sha-256":
		if u.AuthSource == "" {
			u.AuthSource = dbName
			if u.AuthSource == "" {
				u.AuthSource = "admin"
			}
		}
	case "":
		// Only set auth source if there is a request for authentication via non-empty credentials.
		if u.AuthSource == "" && (u.AuthMechanismProperties != nil || u.Username != "" || u.PasswordSet) {
			u.AuthSource = dbName
			if u.AuthSource == "" {
				u.AuthSource = "admin"
			}
		}
	default:
		return optionError{key: "authmechanism", reason: "unsupported auth mechanism"}
	}
	return nil
}

type connectionOption struct {
	pair        string
	queryOffset int // -1 for options from TXT records.
}

func (u *ConnString) addOptions(connectionArgPairs []connectionOption) error {
	var tlsssl *bool // used to determine if tls and ssl options are both specified and set differently.
	for _, option := range connectionArgPairs {
		kv := strings.SplitN(option.pair, "=", 2)
		if len(kv) != 2 || kv[0] == "" {
			if len(kv) != 2 {
				return optionError{reason: "must be a key=value pair"}
			}
			return optionError{reason: "key must not be empty"}
		}

		key, err := url.QueryUnescape(kv[0])
		if err != nil {
			return optionError{reason: "invalid percent-encoding in key"}
		}
		lowerKey := strings.ToLower(key)

		value, err := url.QueryUnescape(kv[1])
		if err != nil {
			return optionError{key: lowerKey, reason: "invalid percent-encoding in value"}
		}

		switch lowerKey {
		case "appname":
			u.AppName = value
		case "authmechanism":
			u.AuthMechanism = value
		case "authmechanismproperties":
			u.AuthMechanismProperties = make(map[string]string)
			pairs := strings.Split(value, ",")
			for _, pair := range pairs {
				kv := strings.SplitN(pair, ":", 2)
				if len(kv) != 2 || kv[0] == "" {
					return optionError{key: lowerKey, reason: "each property must be a KEY:value pair"}
				}
				u.AuthMechanismProperties[kv[0]] = kv[1]
			}
			u.AuthMechanismPropertiesSet = true
		case "authsource":
			u.AuthSource = value
			u.AuthSourceSet = true
		case "compressors":
			compressors := strings.Split(value, ",")
			if len(compressors) < 1 {
				return optionError{key: lowerKey, reason: "must have at least 1 compressor"}
			}
			u.Compressors = compressors
		case "connect":
			switch strings.ToLower(value) {
			case "automatic":
			case "direct":
				u.Connect = SingleConnect
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			if u.DirectConnectionSet {
				expectedValue := u.Connect == SingleConnect // directConnection should be true if connect=direct
				if u.DirectConnection != expectedValue {
					return optionError{key: lowerKey, reason: `conflicts with "directConnection"`}
				}
			}

			u.ConnectSet = true
		case "directconnection":
			switch strings.ToLower(value) {
			case "true":
				u.DirectConnection = true
			case "false":
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			if u.ConnectSet {
				expectedValue := AutoConnect
				if u.DirectConnection {
					expectedValue = SingleConnect
				}

				if u.Connect != expectedValue {
					return optionError{key: lowerKey, reason: `conflicts with "connect"`}
				}
			}
			u.DirectConnectionSet = true
		case "connecttimeoutms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.ConnectTimeout = time.Duration(n) * time.Millisecond
			u.ConnectTimeoutSet = true
		case "heartbeatintervalms", "heartbeatfrequencyms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.HeartbeatInterval = time.Duration(n) * time.Millisecond
			u.HeartbeatIntervalSet = true
		case "journal":
			switch value {
			case "true":
				u.J = true
			case "false":
				u.J = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			u.JSet = true
		case "loadbalanced":
			switch value {
			case "true":
				u.LoadBalanced = true
			case "false":
				u.LoadBalanced = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			u.LoadBalancedSet = true
		case "localthresholdms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.LocalThreshold = time.Duration(n) * time.Millisecond
			u.LocalThresholdSet = true
		case "maxidletimems":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.MaxConnIdleTime = time.Duration(n) * time.Millisecond
			u.MaxConnIdleTimeSet = true
		case "maxpoolsize":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.MaxPoolSize = uint64(n)
			u.MaxPoolSizeSet = true
		case "minpoolsize":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.MinPoolSize = uint64(n)
			u.MinPoolSizeSet = true
		case "maxconnecting":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.MaxConnecting = uint64(n)
			u.MaxConnectingSet = true
		case "readconcernlevel":
			u.ReadConcernLevel = value
		case "readpreference":
			u.ReadPreference = value
		case "readpreferencetags":
			if value == "" {
				// If "readPreferenceTags=" is supplied, append an empty map to tag sets to
				// represent a wild-card.
				u.ReadPreferenceTagSets = append(u.ReadPreferenceTagSets, map[string]string{})
				break
			}

			tags := make(map[string]string)
			items := strings.Split(value, ",")
			for _, item := range items {
				parts := strings.Split(item, ":")
				if len(parts) != 2 {
					return optionError{key: lowerKey, reason: "invalid value"}
				}
				tags[parts[0]] = parts[1]
			}
			u.ReadPreferenceTagSets = append(u.ReadPreferenceTagSets, tags)
		case "maxstaleness", "maxstalenessseconds":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.MaxStaleness = time.Duration(n) * time.Second
			u.MaxStalenessSet = true
		case "replicaset":
			u.ReplicaSet = value
		case "retrywrites":
			switch value {
			case "true":
				u.RetryWrites = true
			case "false":
				u.RetryWrites = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			u.RetryWritesSet = true
		case "retryreads":
			switch value {
			case "true":
				u.RetryReads = true
			case "false":
				u.RetryReads = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			u.RetryReadsSet = true
		case "maxadaptiveretries":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.MaxAdaptiveRetries = uint(n)
			u.MaxAdaptiveRetriesSet = true
		case "enableoverloadretargeting":
			switch value {
			case "true":
				u.EnableOverloadRetargeting = true
			case "false":
				u.EnableOverloadRetargeting = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.EnableOverloadRetargetingSet = true
		case "servermonitoringmode":
			if !IsValidServerMonitoringMode(value) {
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			u.ServerMonitoringMode = value
		case "serverselectiontimeoutms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.ServerSelectionTimeout = time.Duration(n) * time.Millisecond
			u.ServerSelectionTimeoutSet = true
		case "sockettimeoutms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.SocketTimeout = time.Duration(n) * time.Millisecond
			u.SocketTimeoutSet = true
		case "srvmaxhosts":
			// srvMaxHosts can only be set on URIs with the "mongodb+srv" scheme
			if u.Scheme != SchemeMongoDBSRV {
				return optionError{key: lowerKey, reason: `requires the "mongodb+srv" scheme`}
			}

			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.SRVMaxHosts = n
		case "srvservicename":
			// srvServiceName can only be set on URIs with the "mongodb+srv" scheme
			if u.Scheme != SchemeMongoDBSRV {
				return optionError{key: lowerKey, reason: `requires the "mongodb+srv" scheme`}
			}

			// srvServiceName must be between 1 and 62 characters according to
			// our specification. Empty service names are not valid, and the service
			// name (including prepended underscore) should not exceed the 63 character
			// limit for DNS query subdomains.
			if len(value) < 1 || len(value) > 62 {
				return optionError{key: lowerKey, reason: "value must be between 1 and 62 characters"}
			}
			u.SRVServiceName = value
		case "srvallowedhostssuffix":
			if u.Scheme != SchemeMongoDBSRV {
				return optionError{key: lowerKey, reason: `requires the "mongodb+srv" scheme`}
			}

			suffix, err := dns.NormalizeSRVAllowedHostsSuffix(value)
			if err != nil {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.SRVAllowedHostsSuffix = suffix
		case "ssl", "tls":
			switch value {
			case "true":
				u.SSL = true
			case "false":
				u.SSL = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			if tlsssl == nil {
				tlsssl = new(bool)
				*tlsssl = u.SSL
			} else if *tlsssl != u.SSL {
				return optionError{key: lowerKey, reason: "tls and ssl options, when both specified, must be equivalent"}
			}

			u.SSLSet = true
		case "sslclientcertificatekeyfile", "tlscertificatekeyfile":
			u.SSL = true
			u.SSLSet = true
			u.SSLClientCertificateKeyFile = value
			u.SSLClientCertificateKeyFileSet = true
		case "sslclientcertificatekeypassword", "tlscertificatekeyfilepassword":
			u.SSLClientCertificateKeyPassword = func() string { return value }
			u.SSLClientCertificateKeyPasswordSet = true
		case "tlscertificatefile":
			u.SSL = true
			u.SSLSet = true
			u.SSLCertificateFile = value
			u.SSLCertificateFileSet = true
		case "tlsprivatekeyfile":
			u.SSL = true
			u.SSLSet = true
			u.SSLPrivateKeyFile = value
			u.SSLPrivateKeyFileSet = true
		case "sslinsecure", "tlsinsecure":
			switch value {
			case "true":
				u.SSLInsecure = true
			case "false":
				u.SSLInsecure = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			u.SSLInsecureSet = true
		case "sslcertificateauthorityfile", "tlscafile":
			u.SSL = true
			u.SSLSet = true
			u.SSLCaFile = value
			u.SSLCaFileSet = true
		case "timeoutms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.Timeout = time.Duration(n) * time.Millisecond
			u.TimeoutSet = true
		case "tlsdisablecertificaterevocationcheck":
			u.SSL = true
			u.SSLSet = true

			switch value {
			case "true":
				u.SSLDisableCertificateRevocationCheck = true
			case "false":
				u.SSLDisableCertificateRevocationCheck = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.SSLDisableCertificateRevocationCheckSet = true
		case "tlsdisableocspendpointcheck":
			u.SSL = true
			u.SSLSet = true

			switch value {
			case "true":
				u.SSLDisableOCSPEndpointCheck = true
			case "false":
				u.SSLDisableOCSPEndpointCheck = false
			default:
				return optionError{key: lowerKey, reason: "invalid value"}
			}
			u.SSLDisableOCSPEndpointCheckSet = true
		case "w":
			if w, err := strconv.Atoi(value); err == nil {
				if w < 0 {
					return optionError{key: lowerKey, reason: "invalid value"}
				}

				u.WNumber = w
				u.WNumberSet = true
				u.WString = ""
				break
			}

			u.WString = value
			u.WNumberSet = false
		case "zlibcompressionlevel":
			level, err := strconv.Atoi(value)
			if err != nil || (level < -1 || level > 9) {
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			if level == -1 {
				level = wiremessage.DefaultZlibLevel
			}
			u.ZlibLevel = level
			u.ZlibLevelSet = true
		case "zstdcompressionlevel":
			const maxZstdLevel = 22 // https://github.com/facebook/zstd/blob/a880ca239b447968493dd2fed3850e766d6305cc/contrib/linux-kernel/lib/zstd/compress.c#L3291
			level, err := strconv.Atoi(value)
			if err != nil || (level < -1 || level > maxZstdLevel) {
				return optionError{key: lowerKey, reason: "invalid value"}
			}

			if level == -1 {
				level = wiremessage.DefaultZstdLevel
			}
			u.ZstdLevel = level
			u.ZstdLevelSet = true
		default:
			if u.UnknownOptions == nil {
				u.UnknownOptions = make(map[string][]string)
			}
			if _, seen := u.UnknownOptions[lowerKey]; !seen && option.queryOffset >= 0 {
				u.UnknownOptionOffsets = append(u.UnknownOptionOffsets, option.queryOffset)
			}
			u.UnknownOptions[lowerKey] = append(u.UnknownOptions[lowerKey], value)
		}

		if u.Options == nil {
			u.Options = make(map[string][]string)
		}
		u.Options[lowerKey] = append(u.Options[lowerKey], value)
	}
	return nil
}

func (u *ConnString) validateAuth() error {
	switch strings.ToLower(u.AuthMechanism) {
	case "mongodb-x509":
		if u.Password != "" {
			return fmt.Errorf("password cannot be specified for MONGO-X509")
		}
		if u.AuthMechanismProperties != nil {
			return fmt.Errorf("MONGO-X509 cannot have mechanism properties")
		}
	case "mongodb-aws":
		if u.Username != "" && u.Password == "" {
			return fmt.Errorf("username without password is invalid for MONGODB-AWS")
		}
		if u.Username == "" && u.Password != "" {
			return fmt.Errorf("password without username is invalid for MONGODB-AWS")
		}
		var token bool
		for k := range u.AuthMechanismProperties {
			if k != "AWS_SESSION_TOKEN" {
				return invalidAuthPropertyError(k, auth.MongoDBAWS)
			}
			token = true
		}
		if token && u.Username == "" && u.Password == "" {
			return fmt.Errorf("token without username and password is invalid for MONGODB-AWS")
		}
	case "gssapi":
		if u.Username == "" {
			return fmt.Errorf("username required for GSSAPI")
		}
		for k := range u.AuthMechanismProperties {
			if k != "SERVICE_NAME" && k != "CANONICALIZE_HOST_NAME" && k != "SERVICE_REALM" && k != "SERVICE_HOST" {
				return invalidAuthPropertyError(k, auth.GSSAPI)
			}
		}
	case "plain":
		if u.Username == "" {
			return fmt.Errorf("username required for PLAIN")
		}
		if u.Password == "" {
			return fmt.Errorf("password required for PLAIN")
		}
		if u.AuthMechanismProperties != nil {
			return fmt.Errorf("PLAIN cannot have mechanism properties")
		}
	case "scram-sha-1":
		if u.Username == "" {
			return fmt.Errorf("username required for SCRAM-SHA-1")
		}
		if u.Password == "" {
			return fmt.Errorf("password required for SCRAM-SHA-1")
		}
		if u.AuthMechanismProperties != nil {
			return fmt.Errorf("SCRAM-SHA-1 cannot have mechanism properties")
		}
	case "scram-sha-256":
		if u.Username == "" {
			return fmt.Errorf("username required for SCRAM-SHA-256")
		}
		if u.Password == "" {
			return fmt.Errorf("password required for SCRAM-SHA-256")
		}
		if u.AuthMechanismProperties != nil {
			return fmt.Errorf("SCRAM-SHA-256 cannot have mechanism properties")
		}
	case "mongodb-oidc":
		if u.Password != "" {
			return fmt.Errorf("password cannot be specified for MONGODB-OIDC")
		}
	case "":
		if u.UsernameSet && u.Username == "" {
			return fmt.Errorf("username required if URI contains user info")
		}
	default:
		return fmt.Errorf("invalid auth mechanism")
	}
	return nil
}

// invalidAuthPropertyError reports that property is not valid for mechanism.
// It names the property only if IsReportableAuthMechanismProperty allows it.
func invalidAuthPropertyError(property, mechanism string) error {
	if IsReportableAuthMechanismProperty(property) {
		return fmt.Errorf("invalid auth property %q for %s", property, mechanism)
	}
	return fmt.Errorf("invalid auth property for %s", mechanism)
}

func (u *ConnString) validateSSL() error {
	if !u.SSL {
		return nil
	}

	if u.SSLClientCertificateKeyFileSet {
		if u.SSLCertificateFileSet || u.SSLPrivateKeyFileSet {
			return errors.New("the sslClientCertificateKeyFile/tlsCertificateKeyFile URI option cannot be provided " +
				"along with tlsCertificateFile or tlsPrivateKeyFile")
		}
		return nil
	}
	if u.SSLCertificateFileSet && !u.SSLPrivateKeyFileSet {
		return errors.New("the tlsPrivateKeyFile URI option must be provided if the tlsCertificateFile option is specified")
	}
	if u.SSLPrivateKeyFileSet && !u.SSLCertificateFileSet {
		return errors.New("the tlsCertificateFile URI option must be provided if the tlsPrivateKeyFile option is specified")
	}

	if u.SSLDisableOCSPEndpointCheckSet && u.SSLDisableCertificateRevocationCheckSet {
		return errors.New("tlsDisableOCSPEndpointCheck cannot be used with tlsDisableCertificateRevocationCheck")
	}

	if u.SSLInsecureSet && u.SSLDisableOCSPEndpointCheckSet {
		return errors.New("the sslInsecure/tlsInsecure URI option cannot be provided along with " +
			"tlsDisableOCSPEndpointCheck")
	}

	if u.SSLInsecureSet && u.SSLDisableCertificateRevocationCheckSet {
		return errors.New("sslInsecure/tlsInsecure cannot be used with tlsDisableCertificateRevocationCheck")
	}
	return nil
}

// sanitizeHost unescapes host and checks its syntax. It reports failures as a
// parseError or encodingError.
func sanitizeHost(host string) (string, error) {
	if host == "" {
		return host, nil
	}
	unescaped, err := url.QueryUnescape(host)
	if err != nil {
		return "", encodingError{component: "host"}
	}

	_, port, err := net.SplitHostPort(unescaped)
	// this is unfortunate that SplitHostPort actually requires
	// a port to exist.
	if err != nil {
		var addrErr *net.AddrError
		if !errors.As(err, &addrErr) {
			return "", parseError{reason: "invalid host"}
		}
		if addrErr.Err != "missing port in address" {
			if reason, ok := hostSyntaxReasons[addrErr.Err]; ok {
				return "", parseError{reason: reason}
			}
			return "", parseError{reason: "invalid host"}
		}
	}

	if port != "" {
		d, err := strconv.Atoi(port)
		if err != nil {
			return "", parseError{reason: "port must be an integer"}
		}
		if d <= 0 || d >= 65536 {
			return "", parseError{reason: "port must be in the range [1, 65535]"}
		}
	}
	return unescaped, nil
}

// ConnectMode informs the driver on how to connect
// to the server.
type ConnectMode uint8

var _ fmt.Stringer = ConnectMode(0)

// ConnectMode constants.
const (
	AutoConnect ConnectMode = iota
	SingleConnect
)

// String implements the fmt.Stringer interface.
func (c ConnectMode) String() string {
	switch c {
	case AutoConnect:
		return "automatic"
	case SingleConnect:
		return "direct"
	default:
		return "unknown"
	}
}

// Scheme constants
const (
	SchemeMongoDB    = "mongodb"
	SchemeMongoDBSRV = "mongodb+srv"
)

type parser struct {
	dnsResolver *dns.Resolver
	parseOpts   ParseOptions
}

func (p *parser) parse(original string) (*ConnString, error) {
	connStr := &ConnString{}
	connStr.Original = original
	uri := original

	var err error
	switch {
	case strings.HasPrefix(uri, SchemeMongoDBSRV+"://"):
		connStr.Scheme = SchemeMongoDBSRV
		// remove the scheme
		uri = uri[len(SchemeMongoDBSRV)+3:]
	case strings.HasPrefix(uri, SchemeMongoDB+"://"):
		connStr.Scheme = SchemeMongoDB
		// remove the scheme
		uri = uri[len(SchemeMongoDB)+3:]
	default:
		return nil, parseError{reason: `scheme must be "mongodb" or "mongodb+srv"`}
	}

	if idx := strings.Index(uri, "@"); idx != -1 {
		userInfo := uri[:idx]
		uri = uri[idx+1:]

		username := userInfo
		var password string

		if u, p, ok := strings.Cut(userInfo, ":"); ok {
			username = u
			password = p
			connStr.PasswordSet = true
		}

		// Validate and process the username.
		if strings.Contains(username, "/") {
			return nil, parseError{reason: "unescaped slash in username"}
		}
		connStr.Username, err = url.PathUnescape(username)
		if err != nil {
			return nil, encodingError{component: "username"}
		}
		connStr.UsernameSet = true

		// Validate and process the password.
		if strings.Contains(password, ":") {
			return nil, parseError{reason: "unescaped colon in password"}
		}
		if strings.Contains(password, "/") {
			return nil, parseError{reason: "unescaped slash in password"}
		}
		connStr.Password, err = url.PathUnescape(password)
		if err != nil {
			return nil, encodingError{component: "password"}
		}
	}

	// fetch the hosts field
	hosts := uri
	if idx := strings.IndexAny(uri, "/?@"); idx != -1 {
		if uri[idx] == '@' {
			return nil, parseError{reason: "unescaped @ sign in user info"}
		}
		if uri[idx] == '?' {
			return nil, parseError{reason: "must have a / before the query ?"}
		}
		hosts = uri[:idx]
	}

	for _, host := range strings.Split(hosts, ",") {
		host, err = sanitizeHost(host)
		if err != nil {
			return nil, err
		}
		if host != "" {
			connStr.RawHosts = append(connStr.RawHosts, host)
		}
	}
	connStr.Hosts = connStr.RawHosts
	uri = uri[len(hosts):]
	extractedDatabase, err := extractDatabaseFromURI(uri)
	if err != nil {
		return nil, err
	}

	uri = extractedDatabase.uri
	connStr.Database = extractedDatabase.db

	// grab connection arguments from URI
	connectionArgsFromQueryString, err := extractQueryArgsFromURI(uri)
	if err != nil {
		return nil, err
	}

	if connStr.Scheme != SchemeMongoDBSRV && p.parseOpts.SRVHostValidator != nil {
		return nil, ErrSRVHostValidatorWithNonSRVURI
	}

	if connStr.Scheme != SchemeMongoDBSRV && p.parseOpts.SRVAllowedHostsSuffix != nil {
		return nil, ErrSRVAllowedHostsSuffixWithNonSRVURI
	}

	// grab connection arguments from TXT record and enable SSL if "mongodb+srv://"
	var connectionArgsFromTXT []string
	if connStr.Scheme == SchemeMongoDBSRV && p.dnsResolver != nil {
		connectionArgsFromTXT, err = p.dnsResolver.GetConnectionArgsFromTXT(hosts)
		if err != nil {
			return nil, err
		}

		// SSL is enabled by default for SRV, but can be manually disabled with "ssl=false".
		connStr.SSL = true
		connStr.SSLSet = true
	}

	// add connection arguments from URI and TXT records to connstring
	connectionArgPairs := make([]connectionOption, 0, len(connectionArgsFromTXT)+len(connectionArgsFromQueryString))
	for _, pair := range connectionArgsFromTXT {
		connectionArgPairs = append(connectionArgPairs, connectionOption{pair: pair, queryOffset: -1})
	}
	connectionArgPairs = append(connectionArgPairs, connectionArgsFromQueryString...)

	err = connStr.addOptions(connectionArgPairs)
	if err != nil {
		return nil, asOptionError(err)
	}

	// do SRV lookup if "mongodb+srv://"
	if connStr.Scheme == SchemeMongoDBSRV && p.dnsResolver != nil {
		if connStr.SRVAllowedHostsSuffix == "" && p.parseOpts.SRVAllowedHostsSuffix != nil {
			suffix, err := dns.NormalizeSRVAllowedHostsSuffix(*p.parseOpts.SRVAllowedHostsSuffix)
			if err != nil {
				return nil, err
			}
			connStr.SRVAllowedHostsSuffix = suffix
		}

		if connStr.SRVAllowedHostsSuffix != "" && p.parseOpts.SRVHostValidator != nil {
			return nil, ErrSRVAllowedHostsSuffixWithHostValidator
		}

		parsedHosts, err := p.dnsResolver.ParseHosts(hosts, dns.ParseHostsOptions{
			SRVServiceName:     connStr.SRVServiceName,
			AllowedHostsSuffix: connStr.SRVAllowedHostsSuffix,
			HostValidator:      p.parseOpts.SRVHostValidator,
			StopOnErr:          true,
		})
		if err != nil {
			return connStr, err
		}

		// If p.SRVMaxHosts is non-zero and is less than the number of hosts, randomly
		// select SRVMaxHosts hosts from parsedHosts.
		if connStr.SRVMaxHosts > 0 && connStr.SRVMaxHosts < len(parsedHosts) {
			random.Shuffle(len(parsedHosts), func(i, j int) {
				parsedHosts[i], parsedHosts[j] = parsedHosts[j], parsedHosts[i]
			})
			parsedHosts = parsedHosts[:connStr.SRVMaxHosts]
		}

		var hosts []string
		for _, host := range parsedHosts {
			host, err = sanitizeHost(host)
			if err != nil {
				return connStr, parseError{reason: "invalid host in SRV record"}
			}
			if host != "" {
				hosts = append(hosts, host)
			}
		}
		connStr.Hosts = hosts
	}
	if len(connStr.Hosts) == 0 {
		return nil, parseError{reason: "must have at least 1 host"}
	}

	err = connStr.setDefaultAuthParams(extractedDatabase.db)
	if err != nil {
		return nil, asOptionError(err)
	}

	return connStr, nil
}

// IsValidServerMonitoringMode will return true if the given string matches a
// valid server monitoring mode.
func IsValidServerMonitoringMode(mode string) bool {
	return mode == ServerMonitoringModeAuto ||
		mode == ServerMonitoringModeStream ||
		mode == ServerMonitoringModePoll
}

func extractQueryArgsFromURI(uri string) ([]connectionOption, error) {
	if len(uri) == 0 {
		return nil, nil
	}

	if uri[0] != '?' {
		return nil, parseError{reason: "must have a ? separator between path and query"}
	}

	uri = uri[1:]
	if len(uri) == 0 {
		return nil, nil
	}
	var options []connectionOption
	start := 0
	for i := 0; i <= len(uri); i++ {
		if i < len(uri) && uri[i] != ';' && uri[i] != '&' {
			continue
		}
		if i > start {
			options = append(options, connectionOption{pair: uri[start:i], queryOffset: start})
		}
		start = i + 1
	}
	return options, nil
}

type extractedDatabase struct {
	uri string
	db  string
}

// extractDatabaseFromURI is a helper function to retrieve information about
// the database from the passed in URI. It accepts as an argument the currently
// parsed URI and returns the remainder of the uri, the database it found,
// and any error it encounters while parsing.
func extractDatabaseFromURI(uri string) (extractedDatabase, error) {
	if len(uri) == 0 {
		return extractedDatabase{}, nil
	}

	if uri[0] != '/' {
		return extractedDatabase{}, parseError{reason: "must have a / separator between hosts and path"}
	}

	uri = uri[1:]
	if len(uri) == 0 {
		return extractedDatabase{}, nil
	}

	database := uri
	if idx := strings.IndexRune(uri, '?'); idx != -1 {
		database = uri[:idx]
	}

	escapedDatabase, err := url.QueryUnescape(database)
	if err != nil {
		return extractedDatabase{}, encodingError{component: "database name"}
	}

	uri = uri[len(database):]

	return extractedDatabase{
		uri: uri,
		db:  escapedDatabase,
	}, nil
}
