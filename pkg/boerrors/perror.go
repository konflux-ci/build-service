/*
Copyright 2023-2026 Red Hat, Inc.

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

package boerrors

import (
	"errors"
	"fmt"
)

var _ error = (*BuildOpError)(nil)

// BuildOpError extends standard error to:
//  1. Keep persistent / transient property of the error.
//     All errors, except ETransientErrorId considered persistent.
//  2. Have error ID to show the root cause of the error and optionally short message.
type BuildOpError struct {
	// id is used to determine if error is persistent and to know the root cause of the error
	id BOErrorId
	// typically used to log the error message along with nested errors
	err error
	// Optional. To provide extra information about this error
	// If set, it will be appended to the error message returned from Error
	ExtraInfo string
}

func NewBuildOpError(id BOErrorId, err error) *BuildOpError {
	return &BuildOpError{
		id:        id,
		err:       err,
		ExtraInfo: "",
	}
}

func (r BuildOpError) Error() string {
	if r.err == nil {
		return r.ShortError()
	}
	if r.ExtraInfo == "" {
		return r.err.Error()
	} else {
		return fmt.Sprintf("%s %s", r.err.Error(), r.ExtraInfo)
	}
}

func (r BuildOpError) GetErrorId() int {
	return int(r.id)
}

// ShortError returns short message with error ID in case of persistent error or
// standard error message for transient errors.
func (r BuildOpError) ShortError() string {
	if r.id == ETransientError {
		if r.err != nil {
			return r.err.Error()
		}
		return "transient error"
	}
	return fmt.Sprintf("%d: %s", r.id, boErrorMessages[r.id])
}

func (r BuildOpError) IsPersistent() bool {
	return r.id != ETransientError
}

type BOErrorId int

const (
	ETransientError BOErrorId = 0
	EUnknownError   BOErrorId = 1

	// 'pipelines-as-code-secret' secret doesn't exists in 'build-service' namespace nor Component's one.
	EPaCSecretNotFound BOErrorId = 50
	// Validation of 'pipelines-as-code-secret' secret failed
	EPaCSecretInvalid BOErrorId = 51
	// Pipelines as Code public route to receive webhook events doesn't exist in expected namespaces.
	EPaCRouteDoesNotExist BOErrorId = 52
	// An attempt to create another PaC repository object that references the same git repository.
	EPaCDuplicateRepository BOErrorId = 53
	// Git repository url isn't allowed
	EPaCNotAllowedRepositoryUrl BOErrorId = 54
	// Secret explicitly requested via Component spec.source.scmSecret does not exist in the Component's namespace.
	EScmSecretNotFound BOErrorId = 55

	// Happens when Component source repository is hosted on unsupported / unknown git provider.
	// For example: https://my-gitlab.com
	// If self-hosted instance of the supported git providers is used, then "git-provider" annotation must be set:
	// git-provider: gitlab
	EUnknownGitProvider BOErrorId = 60
	// Insecure HTTP can't be used for git repository URL
	EHttpUsedForRepository BOErrorId = 61
	// Wrong git source url used, can't be path to tree/blob etc
	EWrongGitSourceUrl BOErrorId = 62
	// Not existing repo or host in git source url
	ENotExistGitSourceUrl BOErrorId = 63
	// Repository rule violation prevents action
	ERepositoryRuleViolation BOErrorId = 64

	// Happens when configured in cluster Pipelines as Code application is not installed in Component source repository.
	// User must install the application to fix this error.
	EGitHubAppNotInstalled BOErrorId = 70
	// Bad formatted private key
	EGitHubAppMalformedPrivateKey BOErrorId = 71
	// GitHub Application ID is not a valid integer
	EGitHubAppMalformedId BOErrorId = 77
	// Private key doesn't match the GitHub Application
	EGitHubAppPrivateKeyNotMatched BOErrorId = 72
	// GitHub Application with specified ID does not exists.
	// Correct configuration in the AppStudio installation ('pipelines-as-code-secret' secret in 'build-service' namespace).
	EGitHubAppDoesNotExist BOErrorId = 73
	// EGitHubAppSuspended Application in git repository is suspended
	EGitHubAppSuspended BOErrorId = 78

	// EGitHubTokenUnauthorized access token can't be recognized by GitHub and 401 is responded.
	// This error may be caused by a malformed token string or an expired token.
	EGitHubTokenUnauthorized BOErrorId = 74
	// EGitHubNoResourceToOperateOn No resource is suitable for GitHub to handle the request and 404 is responded.
	// Generally, this error could be caused by two cases. One is, operate non-existing resource with an access
	// token that has sufficient scope, e.g. delete a non-existing webhook. Another one is, the access token does
	// not have sufficient scope, e.g. list webhooks from a repository, but scope "read:repo_hook" is set.
	EGitHubNoResourceToOperateOn BOErrorId = 75
	// EGitHubReachRateLimit reach the GitHub REST API rate limit.
	EGitHubReachRateLimit BOErrorId = 76
	// EGitHubBranchDoesntExist GitHub branch does not exist
	EGitHubBranchDoesntExist BOErrorId = 79
	// EGitHubSecretTypeNotSupported the secret type with GitHub App credentials is not supported.
	EGitHubSecretTypeNotSupported BOErrorId = 80

	// EGitLabTokenUnauthorized access token is not recognized by GitLab and 401 is responded.
	// The access token may be malformed or expired.
	EGitLabTokenUnauthorized BOErrorId = 90
	// EGitLabTokenInsufficientScope the access token does not have sufficient scope and 403 is responded.
	EGitLabTokenInsufficientScope BOErrorId = 91
	// EGitLabTokenBlockedAccount  access token has blocked account
	EGitLabTokenBlockedAccount BOErrorId = 92
	// EGitLabSecretTypeNotSupported the secret type with GitLab credentials is not supported.
	EGitLabSecretTypeNotSupported BOErrorId = 93
	// EGitLabBranchDoesntExist GitLab branch doesn't exist
	EGitLabBranchDoesntExist BOErrorId = 94

	// EForgejoTokenUnauthorized access token is not recognized by Forgejo and 401 is responded.
	// The access token may be malformed or expired.
	EForgejoTokenUnauthorized BOErrorId = 110
	// EForgejoTokenInsufficientScope the access token does not have sufficient scope and 403 is responded.
	EForgejoTokenInsufficientScope BOErrorId = 111
	// EForgejoBranchDoesntExist branch does not exist.
	EForgejoBranchDoesntExist BOErrorId = 112
	// EForgejoRepositoryNotFound repository not found, 404 is responded.
	EForgejoRepositoryNotFound BOErrorId = 113
	// EForgejoSecretTypeNotSupported the secret type with Forgejo credentials is not supported.
	EForgejoSecretTypeNotSupported BOErrorId = 114
	// EForgejoGitAppNotSupported Git App functionality is not supported for this provider.
	EForgejoGitAppNotSupported BOErrorId = 115

	// Value of 'image.redhat.com/image' component annotation is not a valid json or the json has invalid structure.
	EFailedToParseImageAnnotation BOErrorId = 200
	// The secret with git credentials specified in component.Spec.Secret does not exist in the user's namespace.
	EComponentGitSecretMissing BOErrorId = 201
	// The secret with image registry credentials specified in 'image.redhat.com/image' annotation does not exist in the user's namespace.
	EComponentImageRegistrySecretMissing BOErrorId = 202
	// The secret with git credentials not given for component with private git repository.
	EComponentGitSecretNotSpecified BOErrorId = 203
	// Value of 'build.appstudio.openshift.io/pipeline' component annotation is not a valid json or the json has invalid structure.
	EFailedToParsePipelineAnnotation BOErrorId = 204

	// EInvalidDevfile devfile of the component is not valid.
	EInvalidDevfile BOErrorId = 220

	// EUnsupportedPipelineRef The pipelineRef selected for a component
	EUnsupportedPipelineRef BOErrorId = 302
	// EMissingParamsForBundleResolver The pipelineRef selected for a component is missing parameters required for the bundle resolver.
	EMissingParamsForBundleResolver BOErrorId = 303
	// EWrongPipelineAnnotation Value of 'build.appstudio.openshift.io/pipeline' component annotation has wrong or missing values
	EWrongPipelineAnnotation BOErrorId = 304
	// EBuildPipelineConfigNotDefined build-pipeline-config configMap not found
	EBuildPipelineConfigNotDefined BOErrorId = 305
	// EBuildPipelineConfigNotValid build-pipeline-config configMap is not valid yaml
	EBuildPipelineConfigNotValid BOErrorId = 306
	// EBuildPipelineInvalid  pipeline in 'build.appstudio.openshift.io/pipeline' doesn't exist in build-pipeline-config configMap
	EBuildPipelineInvalid BOErrorId = 307
	// EMissingPipelineAnnotation 'build.appstudio.openshift.io/pipeline' component annotation is missing
	EMissingPipelineAnnotation BOErrorId = 308

	// EPipelineRetrievalFailed Failed to retrieve a Tekton Pipeline.
	EPipelineRetrievalFailed BOErrorId = 400
	// EPipelineConversionFailed Failed to convert a Tekton Pipeline to the version
	// that build-service supports (e.g. tekton.dev/v1beta1 -> tekton.dev/v1).
	EPipelineConversionFailed BOErrorId = 401
)

var boErrorMessages = map[BOErrorId]string{
	ETransientError: "",
	EUnknownError:   "unknown error",

	EPaCSecretNotFound:          "Pipelines as Code secret does not exist",
	EPaCSecretInvalid:           "Invalid Pipelines as Code secret",
	EPaCRouteDoesNotExist:       "Pipelines as Code public route does not exist",
	EPaCDuplicateRepository:     "Git repository is already handled by Pipelines as Code",
	EPaCNotAllowedRepositoryUrl: "Git repository is restricted from being onboarded. It must be added to the allow list.",
	EScmSecretNotFound:          "Explicitly set scm secret does not exist",

	EUnknownGitProvider:      "unknown git provider of the source repository",
	EHttpUsedForRepository:   "http used for git repository, use secure connection",
	EWrongGitSourceUrl:       "wrong git source url used, can't be path to tree/blob etc",
	ENotExistGitSourceUrl:    "Not existing repo or host in git source url",
	ERepositoryRuleViolation: "Repository rule violation prevents action",

	EGitHubAppNotInstalled:         "GitHub Application is not installed in user repository",
	EGitHubAppMalformedPrivateKey:  "malformed GitHub Application private key",
	EGitHubAppMalformedId:          "malformed GitHub Application ID",
	EGitHubAppPrivateKeyNotMatched: "GitHub Application private key does not match Application ID",
	EGitHubAppDoesNotExist:         "GitHub Application with given ID does not exist",
	EGitHubAppSuspended:            "GitHub Application is suspended for repository",

	EGitHubTokenUnauthorized:     "Access token is unrecognizable by GitHub",
	EGitHubNoResourceToOperateOn: "No resource for finishing the request",
	EGitHubReachRateLimit:        "Reach GitHub REST API rate limit",
	EGitHubBranchDoesntExist:     "GitHub branch does not exist",

	EGitLabTokenInsufficientScope: "GitLab access token does not have enough scope",
	EGitLabTokenUnauthorized:      "Access token is unrecognizable by remote GitLab service",
	EGitLabTokenBlockedAccount:    "Access token has blocked account",
	EGitLabSecretTypeNotSupported: "The secret type with GitLab credentials is not supported",
	EGitLabBranchDoesntExist:      "GitLab branch does not exist",

	EForgejoTokenUnauthorized:      "Access token is unrecognizable by Forgejo service",
	EForgejoTokenInsufficientScope: "Forgejo access token does not have enough scope",
	EForgejoBranchDoesntExist:      "Forgejo branch does not exist",
	EForgejoRepositoryNotFound:     "Forgejo repository not found",
	EForgejoSecretTypeNotSupported: "The secret type with Forgejo credentials is not supported",
	EForgejoGitAppNotSupported:     "Git App functionality is not supported for Forgejo",

	EFailedToParseImageAnnotation:        "Failed to parse image.redhat.com/image annotation value",
	EComponentGitSecretMissing:           "Secret with git credential not found",
	EComponentImageRegistrySecretMissing: "Component image repository secret not found",
	EComponentGitSecretNotSpecified:      "Git credentials for private Component git repository not given",
	EFailedToParsePipelineAnnotation:     "Failed to parse build.appstudio.openshift.io/pipeline annotation value",

	EInvalidDevfile: "Component Devfile is invalid",

	EUnsupportedPipelineRef:         "The pipelineRef for this component is not supported.",
	EMissingParamsForBundleResolver: "The pipelineRef for this component is missing required parameters ('name' and/or 'bundle').",
	EWrongPipelineAnnotation:        "'build.appstudio.openshift.io/pipeline' component annotation has wrong or missing values",
	EBuildPipelineConfigNotDefined:  "build-pipeline-config ConfigMap not found",
	EBuildPipelineConfigNotValid:    "build-pipeline-config ConfigMap data in config.yaml is not valid yaml",
	EBuildPipelineInvalid:           "pipeline referenced in 'build.appstudio.openshift.io/pipeline' annotation doesn't exist in build-pipeline-config ConfigMap",
	EMissingPipelineAnnotation:      "'build.appstudio.openshift.io/pipeline' component annotation is missing",

	EPipelineRetrievalFailed:  "Failed to retrieve the pipeline selected for this component.",
	EPipelineConversionFailed: "Failed to convert the selected pipeline to the supported Tekton API version.",
}

// IsBuildOpError returns true if the specified error is BuildOpError with certain code.
func IsBuildOpError(err error, code BOErrorId) bool {
	var boErr *BuildOpError
	if err != nil && errors.As(err, &boErr) {
		if boErr.GetErrorId() == int(code) {
			return true
		}
	}
	return false
}
