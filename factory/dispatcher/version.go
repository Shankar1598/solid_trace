package dispatcher

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
)

const SupportedMinorVersions = 3

type release struct {
	major, minor, patch int
}

var releaseVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)

func parseRelease(text string) *release {
	match := releaseVersion.FindStringSubmatch(text)
	if match == nil {
		return nil
	}
	var parts [3]int
	for i := range parts {
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return nil
		}
		parts[i] = n
	}
	return &release{major: parts[0], minor: parts[1], patch: parts[2]}
}

func (v release) String() string { return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch) }

func (v release) less(other release) bool {
	if v.major != other.major {
		return v.major < other.major
	}
	if v.minor != other.minor {
		return v.minor < other.minor
	}
	return v.patch < other.patch
}

func minimumCLI(version string) *release {
	own := parseRelease(version)
	if own == nil {
		return nil
	}
	if own.minor < SupportedMinorVersions && own.major > 0 {
		return &release{major: own.major - 1}
	}
	return &release{major: own.major, minor: max(own.minor-SupportedMinorVersions, 0)}
}

func cliVersion(userAgent string) *release {
	product, _, _ := strings.Cut(strings.TrimSpace(userAgent), " ")
	name, version, ok := strings.Cut(product, "/")
	if !ok || !strings.EqualFold(name, "solidtrace") {
		return nil
	}
	return parseRelease(version)
}

func (d *Dispatcher) refuseOldCLIs(next http.Handler) http.Handler {
	minimum := minimumCLI(d.version)
	if minimum == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := cliVersion(r.UserAgent())
		if client == nil || !client.less(*minimum) {
			next.ServeHTTP(w, r)
			return
		}
		writeJSON(w, http.StatusUpgradeRequired, dispatcherapi.Problem{
			Error: fmt.Sprintf("this solidtrace (%s) is too old for this Dispatcher (%s): install solidtrace %s or later",
				client, d.version, minimum),
			MinimumVersion: minimum.String(),
		})
	})
}
