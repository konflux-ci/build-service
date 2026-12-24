/*
Copyright 2026 Red Hat, Inc.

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

package forgejo

import (
	"net/http"
	"net/http/httptest"
	"testing"

	gp "github.com/konflux-ci/build-service/pkg/git/gitprovider"
)

// The Forgejo SDK returns a nil response when the request fails before any HTTP
// response is received (host unreachable, DNS failure, connection reset, ...).
// Every client method must return that as an error instead of dereferencing the
// nil response.
func TestUnreachableHostReturnsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The client queries the API version on creation.
		if r.URL.Path == "/api/v1/version" {
			_, _ = w.Write([]byte(`{"version":"1.22.0"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	baseURL := server.URL + "/"

	client, err := NewForgejoClient("token", baseURL)
	if err != nil {
		t.Fatalf("failed to create Forgejo client: %v", err)
	}

	// Close the server, so that connecting to its address fails from now on.
	server.Close()

	repoURL := baseURL + "owner/repo"

	newMergeRequestData := func() *gp.MergeRequestData {
		return &gp.MergeRequestData{
			CommitMessage: "commit message",
			BranchName:    "build-service-pac",
			Title:         "title",
			Text:          "text",
		}
	}

	tests := []struct {
		name string
		call func() error
	}{
		{
			name: "GetDefaultBranchWithChecks",
			call: func() error {
				_, err := client.GetDefaultBranchWithChecks(repoURL)
				return err
			},
		},
		{
			name: "IsRepositoryPublic",
			call: func() error {
				_, err := client.IsRepositoryPublic(repoURL)
				return err
			},
		},
		{
			name: "DeleteBranch",
			call: func() error {
				_, err := client.DeleteBranch(repoURL, "branch")
				return err
			},
		},
		{
			name: "GetBranchSha",
			call: func() error {
				_, err := client.GetBranchSha(repoURL, "main")
				return err
			},
		},
		{
			name: "DownloadFileContent",
			call: func() error {
				_, err := client.DownloadFileContent(repoURL, "main", ".tekton/pipeline.yaml")
				return err
			},
		},
		{
			name: "IsFileExist",
			call: func() error {
				_, err := client.IsFileExist(repoURL, "main", ".tekton/pipeline.yaml")
				return err
			},
		},
		{
			name: "GetFilesFromDirectory",
			call: func() error {
				_, err := client.GetFilesFromDirectory(repoURL, "main", ".tekton")
				return err
			},
		},
		{
			name: "EnsurePaCMergeRequest",
			call: func() error {
				_, err := client.EnsurePaCMergeRequest(repoURL, newMergeRequestData())
				return err
			},
		},
		{
			name: "UndoPaCMergeRequest",
			call: func() error {
				_, err := client.UndoPaCMergeRequest(repoURL, newMergeRequestData())
				return err
			},
		},
		{
			name: "FindUnmergedPaCMergeRequest",
			call: func() error {
				_, err := client.FindUnmergedPaCMergeRequest(repoURL, newMergeRequestData())
				return err
			},
		},
		{
			name: "SetupPaCWebhook",
			call: func() error {
				return client.SetupPaCWebhook(repoURL, "https://webhook.example.com", "secret")
			},
		},
		{
			name: "DeletePaCWebhook",
			call: func() error {
				return client.DeletePaCWebhook(repoURL, "https://webhook.example.com")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil {
				t.Errorf("%s: expected an error when the Forgejo host is unreachable, got nil", tt.name)
			}
		})
	}
}
