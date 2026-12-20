package command

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/signin"
)

func login(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	device := flags.Bool("device", false, "sign in with a code on another device (for a machine with no browser)")
	ingestFlag := flags.String("ingest-url", "", "the Ingest URL, in place of the one that Console gives")
	makeDefault := flags.Bool("default", false, "make this sign-in the default sign-in")
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return 2
		}
		args = flags.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
	if len(positional) > 1 {
		fmt.Fprintln(env.Stderr, "solidtrace login: give one Console URL")
		return 2
	}

	store := env.store()
	previous, err := store.Load()
	if err != nil && !errors.Is(err, credentials.ErrNotSignedIn) {
		previous = credentials.Credentials{}
	}

	rawURL := previous.InstanceURL
	if len(positional) == 1 {
		rawURL = positional[0]
	}
	if rawURL == "" {
		fmt.Fprintln(env.Stderr, "solidtrace login: give the Console URL, such as 'solidtrace login https://solidtrace.example.com'")
		return 2
	}
	instance, err := signin.CleanURL(rawURL)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace login: %v\n", err)
		return 2
	}

	client := env.signinClient()
	server, err := client.Discover(ctx, instance)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace login: %v\n", err)
		return 1
	}
	ingest, err := ingestURL(*ingestFlag, server, instance, previous)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace login: %v\n", err)
		return 2
	}

	tokens, err := signIn(ctx, client, server, *device, env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace login: %v\n", err)
		return 1
	}

	c := credentials.Credentials{
		InstanceURL:          instance,
		IngestURL:            ingest,
		TokenEndpoint:        server.TokenEndpoint,
		ClientID:             signin.ClientID,
		Resource:             server.Resource(),
		Scope:                tokens.Scope,
		AccessToken:          tokens.AccessToken,
		AccessTokenExpiresAt: tokens.ExpiresAt,
		RefreshToken:         tokens.RefreshToken,
	}
	api := &agentapi.Client{IngestURL: ingest, HTTP: env.HTTP, Tokens: newToken(tokens.AccessToken),
		Version: env.Version, Warnings: env.Stderr}
	list, err := api.CapturedRepositories(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace login: the CLI could not get the captured repositories from %s: %v\n"+
			"The CLI did not keep the sign-in. Give the right Ingest URL with --ingest-url.\n", ingest, err)
		return 1
	}
	c.Organization = &credentials.Organization{Name: list.Organization.Name, Slug: list.Organization.Slug}
	isDefault, err := save(ctx, store, c, *makeDefault, env.Stderr)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace login: keep the sign-in in %s: %v\n", store.Path(), err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Signed in to %s.\n", instance)
	printNotice(env.Stdout, list)
	if !isDefault {
		fmt.Fprintf(env.Stdout, "\nThe default sign-in did not change. A command with a RUN_ID also asks %s, "+
			"when the default Organization says that it has no such Run, or the CLI cannot ask it. "+
			"For other commands, give --org %s, or run 'solidtrace login --default' to make it the default.\n",
			list.Organization.Slug, list.Organization.Slug)
	}
	return 0
}

func logout(ctx context.Context, args []string, env Env) int {
	if len(args) > 0 {
		return wrongCall(env, "logout")
	}
	store := credentials.Store{Dir: env.ConfigDir}
	unlock, err := store.Lock(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace logout: %v\n", err)
		return 1
	}
	defer unlock()
	f, err := store.Read()
	if err == nil {
		_, err = f.SignIn(env.Org)
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace logout: %v\n", err)
		return 1
	}
	slug := cmp.Or(env.Org, f.Default)
	removed := "the Organization " + slug
	if slug == "" {
		removed = "the sign-in to " + f.SignIns[slug].InstanceURL
	}
	f.Remove(slug)
	if err := store.Write(f); err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace logout: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Signed out of %s on this machine.\n", removed)
	switch {
	case len(f.SignIns) == 0:
		fmt.Fprintln(env.Stdout, "This machine has no sign-in now, so no Agent session uploads from it.")
	case f.Default != slug:
		fmt.Fprintf(env.Stdout, "The default sign-in is for %s.\n", cmp.Or(f.Default, f.SignIns[""].InstanceURL))
	}
	return 0
}

func signIn(ctx context.Context, client *signin.Client, server signin.Server, device bool, env Env) (signin.Tokens, error) {
	if !device && env.OpenBrowser != nil {
		tokens, err := client.Browser(ctx, server, env.OpenBrowser, env.Stdout)
		if !errors.Is(err, signin.ErrNoBrowser) {
			return tokens, err
		}
		fmt.Fprintf(env.Stdout, "The browser did not open (%v). Sign in with a code instead.\n", err)
	}
	return client.Device(ctx, server, env.Stdout)
}

func ingestURL(flagValue string, server signin.Server, instance string, previous credentials.Credentials) (string, error) {
	switch {
	case flagValue != "":
		u, err := cleanIngestURL(flagValue)
		if err != nil {
			return "", fmt.Errorf("--ingest-url %w", err)
		}
		return u, nil
	case server.IngestURL != "":
		u, err := cleanIngestURL(server.IngestURL)
		if err != nil {
			return "", fmt.Errorf("the Ingest URL that %s gives: %w. Give the Ingest URL with --ingest-url", instance, err)
		}
		return u, nil
	case previous.InstanceURL == instance && previous.IngestURL != "":
		return previous.IngestURL, nil
	}
	return "", fmt.Errorf("%s does not give its Ingest URL, because it runs an older release. "+
		"Give the Ingest URL with --ingest-url: the login command on Console's Settings → Get started has it", instance)
}

func cleanIngestURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q is not an Ingest URL: give an https:// URL with no user, query or fragment", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	switch {
	case u.Scheme == "https", u.Scheme == "http" && signin.Loopback(u.Hostname()):
		return u.String(), nil
	case u.Scheme == "http":
		return "", fmt.Errorf("%s is not https://: the CLI sends tokens only over HTTPS, or to a loopback address", raw)
	}
	return "", fmt.Errorf("%q is not an Ingest URL: it must start with https://", raw)
}

// newToken is the access token of a sign-in that the CLI does not keep yet.
type newToken string

func (t newToken) Token(context.Context) (string, error) { return string(t), nil }

func (t newToken) Refreshed(context.Context, string) (string, error) {
	return "", errors.New("SolidTrace refused the new access token")
}

// save keeps c in place of its Organization's sign-in, and tells if c is
// the default sign-in. It replaces a file that is not valid, and writes to
// warn which sign-ins the replacement removes.
func save(ctx context.Context, store credentials.Store, c credentials.Credentials, makeDefault bool,
	warn io.Writer) (bool, error) {
	unlock, err := store.Lock(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()
	f, err := store.Read()
	if invalid, ok := errors.AsType[*credentials.InvalidFileError](err); ok {
		f, err = credentials.File{}, nil
		warnReplaced(warn, store, invalid, c.Organization.Slug)
	}
	if err != nil {
		return false, err
	}
	f.Put(c, makeDefault)
	return f.Default == c.Organization.Slug, store.Write(f)
}

func warnReplaced(warn io.Writer, store credentials.Store, invalid *credentials.InvalidFileError, kept string) {
	var removed []string
	for _, slug := range invalid.Slugs {
		switch {
		case slug == kept:
		case slug == "":
			removed = append(removed, "the sign-in with no Organization")
		default:
			removed = append(removed, fmt.Sprintf("%q", slug))
		}
	}
	switch {
	case !invalid.Readable:
		fmt.Fprintf(warn, "solidtrace login: %s was not valid and the CLI could not read its sign-ins, so it "+
			"replaced the file. Run 'solidtrace login' again for each other Organization.", store.Path())
	case len(removed) > 0:
		fmt.Fprintf(warn, "solidtrace login: %s was not valid, so the CLI replaced it and removed these sign-ins: %s. "+
			"Run 'solidtrace login' again for each.", store.Path(), strings.Join(removed, ", "))
	case invalid.Exposed:
		fmt.Fprintf(warn, "solidtrace login: %s was not valid, so the CLI replaced it.", store.Path())
	default:
		return
	}
	if invalid.Exposed {
		fmt.Fprint(warn, " Other users could read its tokens, so sign out of its sign-ins in Console, Settings.")
	}
	fmt.Fprintln(warn)
}

func printNotice(out io.Writer, list agentapi.CapturedRepositories) {
	org := list.Organization.Name
	fmt.Fprintf(out, "This sign-in is for the Organization %s (%s).\n\n", org, list.Organization.Slug)
	if len(list.Repositories) == 0 {
		fmt.Fprintf(out, "%s has no captured repositories, so no Agent session uploads from this machine.\n", org)
		return
	}
	fmt.Fprintf(out, "Your Claude Code Agent sessions in these repositories upload in full to %s, "+
		"and each member of %s can read them:\n", org, org)
	for _, repository := range list.Repositories {
		fmt.Fprintf(out, "  %s\n", repository)
	}
	fmt.Fprintln(out, "\nAgent sessions in other repositories, or in no repository, do not upload.")
}
