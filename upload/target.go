// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"fmt"
	"net/url"
	"strings"

	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// RepositoryTarget turns a git remote into the target component of a
// repository: the identifiers host, owner and repository, from which the
// platform derives the same asset its GitHub, GitLab and Azure DevOps
// integrations create. It accepts https and ssh remotes and the scp-like form,
// with or without ".git":
//
//	https://github.com/acme/app
//	git@github.com:acme/app.git
//	ssh://git@gitlab.com/group/subgroup/project.git
//	https://dev.azure.com/org/project/_git/repo
//
// For GitLab the owner is the full group path. For Azure DevOps the owner is
// "<organization>/<project>".
func RepositoryTarget(remote string) (*fex.Component, error) {
	host, path, err := splitRemote(strings.TrimSpace(remote))
	if err != nil {
		return nil, err
	}
	host = strings.ToLower(host)
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")

	var owner, repo string
	if host == "dev.azure.com" {
		// org/project/_git/repo
		parts := strings.Split(path, "/")
		if len(parts) != 4 || parts[2] != "_git" || parts[0] == "" || parts[1] == "" || parts[3] == "" {
			return nil, fmt.Errorf("repository %q: an Azure DevOps remote is https://dev.azure.com/<organization>/<project>/_git/<repository>", remote)
		}
		owner, repo = parts[0]+"/"+parts[1], parts[3]
	} else {
		i := strings.LastIndex(path, "/")
		if i <= 0 || i == len(path)-1 {
			return nil, fmt.Errorf("repository %q: want <owner>/<repository> after the host", remote)
		}
		owner, repo = path[:i], path[i+1:]
		if host == "github.com" && strings.Contains(owner, "/") {
			return nil, fmt.Errorf("repository %q: a GitHub owner is a single path segment", remote)
		}
	}
	return &fex.Component{
		Id: owner + "/" + repo,
		Identifiers: map[string]string{
			"host":       host,
			"owner":      owner,
			"repository": repo,
		},
	}, nil
}

// splitRemote returns the host and path of a git remote.
func splitRemote(remote string) (string, string, error) {
	if remote == "" {
		return "", "", fmt.Errorf("repository is empty")
	}
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Hostname() == "" {
			return "", "", fmt.Errorf("repository %q is not a git remote URL", remote)
		}
		return u.Hostname(), u.Path, nil
	}
	// scp-like: [user@]host:path
	if at := strings.Index(remote, "@"); at >= 0 {
		remote = remote[at+1:]
	}
	host, path, ok := strings.Cut(remote, ":")
	if !ok || host == "" || path == "" {
		return "", "", fmt.Errorf("repository %q is not a git remote (want https://host/owner/repo or git@host:owner/repo)", remote)
	}
	return host, path, nil
}
