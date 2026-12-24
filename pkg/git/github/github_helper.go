/*
Copyright 2022-2025 Red Hat, Inc.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package github

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/go-github/v45/github"
	"github.com/konflux-ci/build-service/pkg/boerrors"
	gp "github.com/konflux-ci/build-service/pkg/git/gitprovider"
)

func getOwnerAndRepoFromUrl(repoUrl string) (owner string, repository string) {
	// https://github.com/owner/repository
	gitSourceUrlParts := strings.Split(strings.TrimSuffix(repoUrl, ".git"), "/")
	owner = gitSourceUrlParts[3]
	repository = gitSourceUrlParts[4]
	return owner, repository
}

// refineGitHostingServiceError generates expected permanent error from GitHub response.
// If no one is detected, the original error will be returned.
// RefineGitHostingServiceError should be called just after every GitHub API call.
func refineGitHostingServiceError(response *github.Response, originErr error) error {
	if originErr != nil && strings.Contains(originErr.Error(), "Repository rule violations") {
		return boerrors.NewBuildOpError(boerrors.ERepositoryRuleViolation, originErr)
	}

	// go-github APIs do not return a response object if the error is not related to an HTTP request
	// (for example when the host cannot be reached at all).
	if response == nil || response.Response == nil {
		return originErr
	}
	if _, ok := originErr.(*github.RateLimitError); ok {
		return boerrors.NewBuildOpError(boerrors.EGitHubReachRateLimit, originErr)
	}
	switch response.StatusCode {
	case http.StatusUnauthorized:
		// Client's access token can't be recognized by GitHub.
		return boerrors.NewBuildOpError(boerrors.EGitHubTokenUnauthorized, originErr)
	case http.StatusNotFound:
		// No expected resource is found due to insufficient scope set to the client's access token.
		scopes := response.Header["X-Oauth-Scopes"]
		err := boerrors.NewBuildOpError(boerrors.EGitHubNoResourceToOperateOn, originErr)
		if len(scopes) == 0 {
			err.ExtraInfo = "No scope is found from response header. Check it from GitHub settings."
		} else {
			err.ExtraInfo = fmt.Sprintf("Scopes set to access token: %s", strings.Join(scopes, ", "))
		}
		return err
	default:
		return originErr
	}
}

// githubStatusCode returns the HTTP status of a GitHub API response, or 0 when the
// request failed before any HTTP response existed (host unreachable, DNS
// failure, connection reset, ...).
func githubStatusCode(response *github.Response) int {
	if response == nil || response.Response == nil {
		return 0
	}
	return response.StatusCode
}

func (g *GithubClient) branchExist(owner, repository, branch string) (bool, error) {
	_, resp, err := g.client.Git.GetRef(g.ctx, owner, repository, "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}
	if resp == nil {
		return false, err
	}
	if githubStatusCode(resp) == http.StatusNotFound {
		return false, nil
	}

	return false, refineGitHostingServiceError(resp, err)
}

func (g *GithubClient) getBranch(owner, repository, branch string) (*github.Reference, error) {
	ref, resp, err := g.client.Git.GetRef(g.ctx, owner, repository, "refs/heads/"+branch)
	if err == nil {
		return ref, nil
	}
	if resp == nil {
		return nil, err
	}
	if githubStatusCode(resp) == http.StatusNotFound {
		return nil, boerrors.NewBuildOpError(boerrors.EGitHubBranchDoesntExist, err)
	}

	return nil, refineGitHostingServiceError(resp, err)
}

func (g *GithubClient) createBranch(owner, repository, branch, baseBranch string) (*github.Reference, error) {
	baseBranchRef, err := g.getBranch(owner, repository, baseBranch)
	if err != nil {
		return nil, err
	}
	newBranchRef := &github.Reference{
		Ref:    github.String("refs/heads/" + branch),
		Object: &github.GitObject{SHA: baseBranchRef.Object.SHA},
	}
	ref, resp, err := g.client.Git.CreateRef(g.ctx, owner, repository, newBranchRef)
	return ref, refineGitHostingServiceError(resp, err)
}

func (g *GithubClient) deleteBranch(owner, repository, branch string) (bool, error) {
	resp, err := g.client.Git.DeleteRef(g.ctx, owner, repository, "refs/heads/"+branch)
	if err != nil {
		if resp != nil && resp.Response != nil && resp.Response.StatusCode == http.StatusUnprocessableEntity {
			// The given branch doesn't exist
			return false, nil
		}
		return false, refineGitHostingServiceError(resp, err)
	}
	return true, nil
}

func (g *GithubClient) getDefaultBranch(owner, repository string) (string, error) {
	repositoryInfo, resp, err := g.client.Repositories.Get(g.ctx, owner, repository)
	if err != nil {
		return "", refineGitHostingServiceError(resp, err)
	}
	if repositoryInfo == nil {
		return "", fmt.Errorf("repository info is empty in GitHub API response")
	}
	return *repositoryInfo.DefaultBranch, nil
}

// downloadFileContent retrieves requested file.
// filePath must be the full path to the file.
func (g *GithubClient) downloadFileContent(owner, repository, branch, filePath string) ([]byte, error) {
	opts := &github.RepositoryContentGetOptions{
		Ref: "refs/heads/" + branch,
	}

	fileContentReader, resp, err := g.client.Repositories.DownloadContents(g.ctx, owner, repository, filePath, opts)
	if err != nil {
		// It's not clear when it returns 404 or 200 with the error message. Check both.
		if (resp != nil && resp.Response != nil && resp.Response.StatusCode == http.StatusNotFound) || strings.Contains(err.Error(), "no file named") {
			// Given file not found
			return nil, errors.New("not found")
		}

		return nil, refineGitHostingServiceError(resp, err)
	}

	return io.ReadAll(fileContentReader)
}

// filesUpToDate checks if all given files have expected content in remote git repository.
func (g *GithubClient) filesUpToDate(owner, repository, branch string, files []gp.RepositoryFile) (bool, error) {
	for _, file := range files {
		fileContent, err := g.downloadFileContent(owner, repository, branch, file.FullPath)
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				if file.Delete {
					// Already gone - up to date
					continue
				}
				// File not found
				return false, nil
			}
			return false, err
		}

		if file.Delete {
			// File should have been deleted but still exists
			return false, nil
		}

		if !bytes.Equal(fileContent, file.Content) {
			return false, nil
		}
	}
	return true, nil
}

// filesExistInDirectory checks if given files exist under specified directory.
// Returns subset of given files which exist.
func (g *GithubClient) filesExistInDirectory(owner, repository, branch, directoryPath string, files []gp.RepositoryFile) ([]gp.RepositoryFile, error) {
	existingFiles := make([]gp.RepositoryFile, 0, len(files))

	opts := &github.RepositoryContentGetOptions{
		Ref: "refs/heads/" + branch,
	}
	_, dirContent, resp, err := g.client.Repositories.GetContents(g.ctx, owner, repository, directoryPath, opts)
	if err != nil {
		switch githubStatusCode(resp) {
		case http.StatusUnauthorized:
			return existingFiles, boerrors.NewBuildOpError(boerrors.EGitHubTokenUnauthorized, err)
		case http.StatusNotFound:
			return existingFiles, nil
		}
		return existingFiles, err
	}

	for _, file := range dirContent {
		if file.GetType() != "file" {
			continue
		}
		for _, f := range files {
			if file.GetPath() == f.FullPath {
				existingFiles = append(existingFiles, gp.RepositoryFile{FullPath: file.GetPath()})
				break
			}
		}
	}

	return existingFiles, nil
}

// TODO remove after only new model is used and old model is gone
// filesInDirectory returns all files existing under the specified directory.
func (g *GithubClient) filesInDirectory(owner, repository, branch, directoryPath string) ([]gp.RepositoryFile, error) {
	files := []gp.RepositoryFile{}

	opts := &github.RepositoryContentGetOptions{
		Ref: "refs/heads/" + branch,
	}
	_, dirContent, resp, err := g.client.Repositories.GetContents(g.ctx, owner, repository, directoryPath, opts)
	if err != nil {
		switch githubStatusCode(resp) {
		case http.StatusUnauthorized:
			return files, boerrors.NewBuildOpError(boerrors.EGitHubTokenUnauthorized, err)
		case http.StatusNotFound:
			return files, nil
		}
		return files, err
	}

	for _, file := range dirContent {
		if file.GetType() != "file" {
			continue
		}
		files = append(files, gp.RepositoryFile{FullPath: file.GetPath()})
	}

	return files, nil
}

// createTree builds a tree with the given files added/updated, and, for files marked with Delete, removed.
func (g *GithubClient) createTree(owner, repository string, baseRef *github.Reference, files []gp.RepositoryFile) (tree *github.Tree, err error) {
	// Load each file into the tree.
	entries := []*github.TreeEntry{}
	for _, file := range files {
		if file.Delete {
			// Omitting both SHA and Content signals deletion of the path (see github.TreeEntry.MarshalJSON).
			entries = append(entries, &github.TreeEntry{Path: github.String(file.FullPath), Type: github.String("blob"), Mode: github.String("100644")})
			continue
		}
		entries = append(entries, &github.TreeEntry{Path: github.String(file.FullPath), Type: github.String("blob"), Content: github.String(string(file.Content)), Mode: github.String("100644")})
	}

	tree, resp, err := g.client.Git.CreateTree(g.ctx, owner, repository, *baseRef.Object.SHA, entries)
	return tree, refineGitHostingServiceError(resp, err)
}

func (g *GithubClient) deleteFromTree(owner, repository string, baseRef *github.Reference, files []gp.RepositoryFile) (tree *github.Tree, err error) {
	// Delete each file from the tree.
	entries := []*github.TreeEntry{}
	for _, file := range files {
		entries = append(entries, &github.TreeEntry{
			Path: github.String(file.FullPath),
			Type: github.String("blob"),
			Mode: github.String("100644"),
		})
	}

	tree, resp, err := g.client.Git.CreateTree(g.ctx, owner, repository, *baseRef.Object.SHA, entries)
	return tree, refineGitHostingServiceError(resp, err)
}

// getCommitAuthor returns a CommitAuthor for the given name and email, or nil
// if the name identifies a GitHub App bot (suffix "[bot]"), letting GitHub set
// the author from the installation token so the commit is auto-signed.
func getCommitAuthor(authorName, authorEmail string) *github.CommitAuthor {
	if strings.HasSuffix(authorName, "[bot]") {
		return nil
	}
	date := time.Now()
	return &github.CommitAuthor{Date: &date, Name: &authorName, Email: &authorEmail}
}

// addCommitToBranch creates commit on top of the given branch reference with provided files.
// nolint:dupl // Extracting create the commit using the tree doesn't make sense now.
func (g *GithubClient) addCommitToBranch(owner, repository, authorName, authorEmail, commitMessage string, signedOff bool, files []gp.RepositoryFile, ref *github.Reference) error {
	// Get the parent commit to attach the commit to.
	parent, resp, err := g.client.Repositories.GetCommit(g.ctx, owner, repository, *ref.Object.SHA, nil)
	if err != nil {
		return refineGitHostingServiceError(resp, err)
	}
	// This is not always populated, but is needed.
	parent.Commit.SHA = parent.SHA

	tree, err := g.createTree(owner, repository, ref, files)
	if err != nil {
		return err
	}
	if signedOff {
		commitMessage = fmt.Sprintf("%s\n\nSigned-off-by: %s <%s>", commitMessage, authorName, authorEmail)
	}

	// Create the commit using the tree.
	commitAuthor := getCommitAuthor(authorName, authorEmail)
	commit := &github.Commit{Author: commitAuthor, Committer: commitAuthor, Message: &commitMessage, Tree: tree, Parents: []*github.Commit{parent.Commit}}
	newCommit, resp, err := g.client.Git.CreateCommit(g.ctx, owner, repository, commit)
	if err != nil {
		return refineGitHostingServiceError(resp, err)
	}

	// Attach the created commit to the given branch.
	ref.Object.SHA = newCommit.SHA
	_, resp, err = g.client.Git.UpdateRef(g.ctx, owner, repository, ref, false)
	return refineGitHostingServiceError(resp, err)
}

// Creates commit into specified branch that deletes given files.
// nolint:dupl // Extracting create the commit using the tree doesn't make sense now.
func (g *GithubClient) addDeleteCommitToBranch(owner, repository, authorName, authorEmail, commitMessage string, signedOff bool, files []gp.RepositoryFile, ref *github.Reference) error {
	// Get the parent commit to attach the commit to.
	parent, resp, err := g.client.Repositories.GetCommit(g.ctx, owner, repository, *ref.Object.SHA, nil)
	if err != nil {
		return refineGitHostingServiceError(resp, err)
	}
	// This is not always populated, but needed.
	parent.Commit.SHA = parent.SHA

	tree, err := g.deleteFromTree(owner, repository, ref, files)
	if err != nil {
		return err
	}
	if signedOff {
		commitMessage = fmt.Sprintf("%s\n\nSigned-off-by: %s <%s>", commitMessage, authorName, authorEmail)
	}

	// Create the commit using the tree.
	commitAuthor := getCommitAuthor(authorName, authorEmail)
	commit := &github.Commit{Author: commitAuthor, Committer: commitAuthor, Message: &commitMessage, Tree: tree, Parents: []*github.Commit{parent.Commit}}
	newCommit, resp, err := g.client.Git.CreateCommit(g.ctx, owner, repository, commit)
	if err != nil {
		return refineGitHostingServiceError(resp, err)
	}

	// Attach the created commit to the given branch.
	ref.Object.SHA = newCommit.SHA
	_, resp, err = g.client.Git.UpdateRef(g.ctx, owner, repository, ref, false)
	return refineGitHostingServiceError(resp, err)
}

// findPullRequestByBranchesWithinRepository searches for a PR within repository by current and target (base) branch.
func (g *GithubClient) findPullRequestByBranchesWithinRepository(owner, repository, branchName, baseBranchName string) (*github.PullRequest, error) {
	opts := &github.PullRequestListOptions{
		State:       "open",
		Base:        baseBranchName,
		Head:        owner + ":" + branchName,
		ListOptions: github.ListOptions{PerPage: 100},
	}
	prs, resp, err := g.client.PullRequests.List(g.ctx, owner, repository, opts)
	if err != nil {
		return nil, refineGitHostingServiceError(resp, err)
	}
	switch len(prs) {
	case 0:
		return nil, nil
	case 1:
		return prs[0], nil
	default:
		return nil, fmt.Errorf("failed to find pull request by branch %s: %d matches found", opts.Head, len(prs))
	}
}

// createPullRequestWithinRepository create a new pull request into the same repository.
// Returns url to the created pull request.
func (g *GithubClient) createPullRequestWithinRepository(owner, repository, branchName, baseBranchName, prTitle, prText string) (string, error) {
	branch := fmt.Sprintf("%s:%s", owner, branchName)

	newPRData := &github.NewPullRequest{
		Title:               &prTitle,
		Head:                &branch,
		Base:                &baseBranchName,
		Body:                &prText,
		MaintainerCanModify: github.Bool(true),
	}

	pr, resp, err := g.client.PullRequests.Create(g.ctx, owner, repository, newPRData)
	if err != nil {
		return "", refineGitHostingServiceError(resp, err)
	}

	return pr.GetHTMLURL(), nil
}

// getWebhookByTargetUrl returns webhook by its target url or nil if such webhook doesn't exist.
func (g *GithubClient) getWebhookByTargetUrl(owner, repository, webhookTargetUrl string) (*github.Hook, error) {
	// Suppose that the repository does not have more than 100 webhooks
	listOpts := &github.ListOptions{PerPage: 100}
	webhooks, resp, err := g.client.Repositories.ListHooks(g.ctx, owner, repository, listOpts)
	if err != nil {
		return nil, refineGitHostingServiceError(resp, err)
	}

	for _, webhook := range webhooks {
		if webhook.Config["url"] == webhookTargetUrl {
			return webhook, nil
		}
	}
	// Webhook with the given URL not found
	return nil, nil
}

func (g *GithubClient) createWebhook(owner, repository string, webhook *github.Hook) (*github.Hook, error) {
	webhook, resp, err := g.client.Repositories.CreateHook(g.ctx, owner, repository, webhook)
	return webhook, refineGitHostingServiceError(resp, err)
}

func (g *GithubClient) updateWebhook(owner, repository string, webhook *github.Hook) (*github.Hook, error) {
	webhook, resp, err := g.client.Repositories.EditHook(g.ctx, owner, repository, *webhook.ID, webhook)
	return webhook, refineGitHostingServiceError(resp, err)
}

func (g *GithubClient) deleteWebhook(owner, repository string, webhookId int64) error {
	resp, err := g.client.Repositories.DeleteHook(g.ctx, owner, repository, webhookId)
	if err != nil {
		if resp == nil || resp.Response == nil {
			// No HTTP response was received, so the outcome is unknown.
			// Return the SDK error.
			return err
		}
		switch githubStatusCode(resp) {
		case http.StatusUnauthorized:
			return boerrors.NewBuildOpError(boerrors.EGitHubTokenUnauthorized, err)
		case 404:
			// Note: GitHub responds 404 in the following two cases:
			// 1) delete a nonexisting hook with sufficient scope
			// 2) delete an existing hook without sufficient scope.
			return nil
		}
	}
	return nil
}

func (g *GithubClient) getRepositoryInfo(owner, repository string) (*github.Repository, error) {
	repo, resp, err := g.client.Repositories.Get(g.ctx, owner, repository)
	if err != nil {
		if githubStatusCode(resp) == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	return repo, nil
}

func (g *GithubClient) getAppUserID(userName string) (int64, error) {
	user, _, err := g.client.Users.Get(g.ctx, userName)
	if err != nil {
		return 0, err
	}
	return *user.ID, nil
}

// CheckGitUrlError returns more specific git error
func CheckGitUrlError(err error) error {
	var boErr *boerrors.BuildOpError
	if errors.As(err, &boErr) {
		return err
	}
	if strings.Contains(err.Error(), "404 Not Found") || strings.Contains(err.Error(), "no such host") {
		return boerrors.NewBuildOpError(boerrors.ENotExistGitSourceUrl, fmt.Errorf("git source URL host is invalid or repository doesn't exist"))
	}
	return err
}
