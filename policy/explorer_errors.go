// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

// notApplicablePrefix starts the message of the error for an asset nothing
// applies to; the object type (policies, querypacks) follows.
const notApplicablePrefix = "asset doesn't support any "

// notApplicableHint follows the message where a scan that reports only its
// errors explains it. The link to the asset comes after it.
const notApplicableHint = "\nWe could not find a policy that matches your asset.\nEnable policies at:"

var notApplicableMessage = func() *regexp.Regexp {
	message := regexp.QuoteMeta(notApplicablePrefix) + `\w+`
	full := `(?:\w+ \(after \d+ attempt\(s\)\): )*rpc error: code = InvalidArgument desc = ` + message
	hint := regexp.QuoteMeta(notApplicableHint) + `[^\n]*`
	return regexp.MustCompile(`^(?:` + full + `|(?:` + full + `|` + message + `)` + hint + `)\n?$`)
}()

type ErrorStatusCode uint32

const (
	Unknown ErrorStatusCode = iota + 100
	NotApplicable
	NoQueries
)

func (e ErrorStatusCode) String() string {
	switch e {
	case NotApplicable:
		return "NotApplicable"
	case NoQueries:
		return "NoQueries"
	default:
		return "Unknown"
	}
}

func NewAssetMatchError(mrn string, objectType string, errorReason string, assetFilters []*Mquery, supported *Filters) error {
	if len(assetFilters) == 0 {
		msg := notApplicablePrefix + objectType
		st := status.New(codes.InvalidArgument, msg)

		std, err := st.WithDetails(&errdetails.ErrorInfo{
			Domain: POLICY_SERVICE_NAME,
			Reason: errorReason,
			Metadata: map[string]string{
				"mrn":       mrn,
				"errorCode": NotApplicable.String(),
			},
		})
		if err != nil {
			log.Error().Err(err).Msg("could not send status with additional information")
			return st.Err()
		}
		return std.Err()
	}

	supportedSummary := supported.Summarize()
	var supportedPrefix string
	if supportedSummary == "" {
		supportedPrefix = objectType + " didn't provide any filters"
	} else {
		supportedPrefix = objectType + " support: "
	}

	filters := make([]string, len(assetFilters))
	for i := range assetFilters {
		filters[i] = strings.TrimSpace(assetFilters[i].Mql)
	}
	sort.Strings(filters)
	foundSummary := strings.Join(filters, ", ")
	foundPrefix := "asset supports: "

	msg := "asset isn't supported by any " + objectType + "\n" +
		supportedPrefix + supportedSummary + "\n" +
		foundPrefix + foundSummary + "\n"
	return status.Error(codes.InvalidArgument, msg)
}

// IsNotApplicable tells whether err, or an error it wraps, says that nothing
// applies to an asset: no policy (or query pack) has a filter that matches
// it. NewAssetMatchError marks that case with the NotApplicable error code.
// An asset like that was not scanned, but nothing went wrong with it either.
func IsNotApplicable(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		st, ok := status.FromError(err)
		if !ok {
			continue
		}
		for _, detail := range st.Details() {
			info, ok := detail.(*errdetails.ErrorInfo)
			if ok && info.Domain == POLICY_SERVICE_NAME && info.Metadata["errorCode"] == NotApplicable.String() {
				return true
			}
		}
	}
	return false
}

// IsNotApplicableMessage tells the same from an error's text. Reports keep
// asset errors as text, so whoever prints one has only that. The whole text has
// to be that error, as it comes from the resolver, from the retry around it or
// from the report of a scan's errors: an error with another cause can contain
// the same words.
func IsNotApplicableMessage(msg string) bool {
	return notApplicableMessage.MatchString(msg)
}
