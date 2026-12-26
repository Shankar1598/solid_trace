package main

import (
	"context"
	"fmt"
	"os"

	"github.com/solidtrace/cli/version"
	"github.com/solidtrace/factory/wrapper"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version.Version)
		return
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case wrapper.StopHookCommand:
			os.Exit(wrapper.StopHook(os.Stdin, os.Stdout, os.Stderr, os.Getenv))
		case wrapper.SubagentHookCommand:
			wrapper.SubagentHook(os.Stdin, os.Getenv)
			return
		case wrapper.HarnessEnvCommand:
			os.Exit(wrapper.HarnessEnv(os.Args[2:], os.Environ(), os.Stderr))
		case wrapper.PrepareShellsCommand:
			os.Exit(wrapper.PrepareShells(os.Args[2:], os.Stderr))
		case wrapper.MCPHeadersCommand:
			os.Exit(wrapper.MCPHeaders(os.Args[2:], os.Stdout, os.Stderr))
		case wrapper.InstallPluginCommand:
			os.Exit(wrapper.InstallPlugin(os.Args[2:], os.Stderr))
		case wrapper.RepoPluginsCommand:
			os.Exit(wrapper.RepoPlugins(os.Args[2:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(wrapper.Main(context.Background(), os.Getenv, os.Environ(), os.Stderr))
}
