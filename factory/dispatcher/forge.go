package dispatcher

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

type forgeKind struct {
	kind, title string
	build       func(Config, connection) forge.Forge
}

var forgeHosts = map[string]forgeKind{
	forge.BitbucketHost: {kind: dispatcherapi.ForgeBitbucket, title: "Bitbucket Cloud",
		build: func(c Config, conn connection) forge.Forge {
			return &forge.Bitbucket{APIURL: c.BitbucketAPIURL, GitURL: c.BitbucketGitURL,
				Token: conn.token, Email: conn.email, WIPRefs: c.WIPRefs}
		}},
}

func forgeKindOf(repository string) (forgeKind, error) {
	host, _, _ := strings.Cut(repository, "/")
	k, ok := forgeHosts[host]
	if !ok {
		return forgeKind{}, fmt.Errorf("the repository %s is not on a host that this Dispatcher knows (%s)",
			quote(repository), strings.Join(slices.Sorted(maps.Keys(forgeHosts)), ", "))
	}
	return k, nil
}

func isForgeKind(kind string) bool {
	for _, k := range forgeHosts {
		if k.kind == kind {
			return true
		}
	}
	return false
}

func (k forgeKind) checkConnectionKind(repository, name, kind string) error {
	switch {
	case kind == k.kind:
		return nil
	case !isForgeKind(kind):
		return fmt.Errorf("the connection %s is of the kind %q, which this Dispatcher does not know as a forge", name, kind)
	}
	return fmt.Errorf("the repository %s needs a %s connection, not the %s connection %s", repository, k.kind, kind, name)
}

func (d *Dispatcher) forgeOf(organizationID, repository, name string) (forge.Forge, error) {
	var c connection
	if name != "" {
		var err error
		c, err = d.store.connection(organizationID, name)
		if errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("the Organization has no forge connection %s: an Admin makes it with "+
				"'solidtrace connections set'", name)
		}
		if err != nil {
			return nil, fmt.Errorf("read the forge connection %s: %w", name, err)
		}
	}
	return d.forgeWith(repository, name, c)
}

func (d *Dispatcher) forgeWith(repository, name string, c connection) (forge.Forge, error) {
	k, err := forgeKindOf(repository)
	if err != nil {
		return nil, err
	}
	if name != "" {
		if err := k.checkConnectionKind(repository, name, c.kind); err != nil {
			return nil, err
		}
	}
	return k.build(d.config, c), nil
}

func (d *Dispatcher) connectedForge(organizationID, repository, name string) (forge.Forge, error) {
	if name == "" {
		return nil, errors.New("the Project's Factory settings name no forge connection: " +
			"an Admin names one with 'solidtrace projects set'")
	}
	return d.forgeOf(organizationID, repository, name)
}
