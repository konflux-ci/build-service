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

package gitlab

import "testing"

// The GitLab SDK returns a nil response when the request fails before any HTTP
// response is received (host unreachable, DNS failure, connection reset, ...).
// Every client method must return that as an error instead of dereferencing the
// nil response.
func TestUnreachableHostReturnsError(t *testing.T) {
	// Port 1 is reserved and nothing listens there, so connecting fails before
	// any HTTP response exists.
	client, err := newGitlabClient("token", "http://127.0.0.1:1/")
	if err != nil {
		t.Fatalf("failed to create GitLab client: %v", err)
	}

	if _, err := client.branchExist("owner/repo", "main"); err == nil {
		t.Error("branchExist returned no error for an unreachable host")
	}
	if _, err := client.getDefaultBranch("owner/repo"); err == nil {
		t.Error("getDefaultBranch returned no error for an unreachable host")
	}
	if _, err := client.deleteBranch("owner/repo", "main"); err == nil {
		t.Error("deleteBranch returned no error for an unreachable host")
	}
	if err := client.createBranch("owner/repo", "new", "main"); err == nil {
		t.Error("createBranch returned no error for an unreachable host")
	}
}
