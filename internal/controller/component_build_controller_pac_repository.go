/*
Copyright 2021-2025 Red Hat, Inc.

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

package controllers

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	compv1alpha1 "github.com/konflux-ci/application-api/api/konflux/v1alpha1"
	compapiv1alpha1 "github.com/konflux-ci/application-api/api/v1alpha1" // TODO remove after only new model is used and old model is gone
	pacv1alpha1 "github.com/openshift-pipelines/pipelines-as-code/pkg/apis/pipelinesascode/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/konflux-ci/build-service/pkg/boerrors"
	"github.com/konflux-ci/build-service/pkg/common"
	l "github.com/konflux-ci/build-service/pkg/logs"
)

const (
	BuildsEnabledParamName   = "builds_enabled"
	PacTargetBranchFilterKey = "pac.target_branch"
)

// findPaCRepositoryForComponent searches for existing matching PaC repository object for given component.
// The search makes sense only in the same namespace.
func (r *ComponentBuildReconciler) findPaCRepositoryForComponent(ctx context.Context, component *compv1alpha1.Component) (*pacv1alpha1.Repository, error) {
	log := ctrllog.FromContext(ctx)

	pacRepositoriesList := &pacv1alpha1.RepositoryList{}
	err := r.Client.List(ctx, pacRepositoriesList, &client.ListOptions{Namespace: component.Namespace})
	if err != nil {
		log.Error(err, "failed to list PaC repositories")
		return nil, err
	}

	gitUrl := getGitRepoUrl(*component)
	for _, pacRepository := range pacRepositoriesList.Items {
		if pacRepository.Spec.URL == gitUrl {
			return &pacRepository, nil
		}
	}
	return nil, nil
}

// TODO remove after only new model is used and old model is gone
// findPaCRepositoryForComponent searches for existing matching PaC repository object for given component.
// The search makes sense only in the same namespace.
func (r *ComponentBuildReconcilerOldModel) findPaCRepositoryForComponent(ctx context.Context, component *compapiv1alpha1.Component) (*pacv1alpha1.Repository, error) {
	log := ctrllog.FromContext(ctx)

	pacRepositoriesList := &pacv1alpha1.RepositoryList{}
	err := r.Client.List(ctx, pacRepositoriesList, &client.ListOptions{Namespace: component.Namespace})
	if err != nil {
		log.Error(err, "failed to list PaC repositories")
		return nil, err
	}

	gitUrl := getGitRepoUrlOldModel(*component)
	for _, pacRepository := range pacRepositoriesList.Items {
		if pacRepository.Spec.URL == gitUrl {
			return &pacRepository, nil
		}
	}
	return nil, nil
}

// equalStringSlicesAsSet compares two string slices as mathematical sets.
// Returns true if both slices contain the same unique elements, regardless of order or duplicates.
func equalStringSlicesAsSet(a, b []string) bool {
	aSet := make(map[string]bool)
	for _, item := range a {
		aSet[item] = true
	}

	bSet := make(map[string]bool)
	for _, item := range b {
		bSet[item] = true
	}

	return reflect.DeepEqual(aSet, bSet)
}

// getUniqueStrings returns a slice containing only the unique elements from the input slice.
func getUniqueStrings(items []string) []string {
	result := []string{}
	for _, item := range items {
		if !slices.Contains(result, item) {
			result = append(result, item)
		}
	}
	return result
}

// updatePaCRepositorySkipBuildsParams updates the PaC repository parameters based on the skip builds map.
// Returns true if any parameters were updated, false otherwise.
func updatePaCRepositorySkipBuildsParams(repository *pacv1alpha1.Repository, skipBuildsMap map[string]bool) bool {
	// Build desired params based on skipBuildsMap
	desiredParams := []pacv1alpha1.Params{}
	for revision, skipBuilds := range skipBuildsMap {
		// The applyParamFilter defines when the parameter is passed to the pipeline run.
		applyParamFilter := getPaCParamFilterForRevision(revision)
		desiredParams = append(desiredParams, pacv1alpha1.Params{
			Name:   BuildsEnabledParamName,
			Value:  strconv.FormatBool(!skipBuilds),
			Filter: applyParamFilter,
		})
	}

	// Check if params need to be updated
	if repository.Spec.Params == nil {
		repository.Spec.Params = &desiredParams
		return true
	}

	updatedParams := *repository.Spec.Params
	paramsUpdated := false

	// Check each desired param against existing params
	// Params for removed branches are removed during version cleanup
	for _, desired := range desiredParams {
		found := false
		for i := range updatedParams {
			if updatedParams[i].Name == desired.Name && updatedParams[i].Filter == desired.Filter {
				found = true
				// Update value if different
				if updatedParams[i].Value != desired.Value {
					updatedParams[i].Value = desired.Value
					paramsUpdated = true
				}
				break
			}
		}
		// Add new param if not found
		if !found {
			updatedParams = append(updatedParams, desired)
			paramsUpdated = true
		}
	}

	if paramsUpdated {
		repository.Spec.Params = &updatedParams
	}

	return paramsUpdated
}

// nolint:dupl
func (r *ComponentBuildReconciler) ensurePaCRepository(ctx context.Context, component *compv1alpha1.Component, pacConfig *corev1.Secret, repositorySettings *compv1alpha1.RepositorySettings, skipBuildsMap map[string]bool) (string, error) {
	log := ctrllog.FromContext(ctx)

	// Check multi component git repository scenario.
	// It's not possible to determine multi component git repository scenario by context directory field,
	// therefore it's required to do the check for all components.
	// For example, there are several dockerfiles in the same git repository
	// and each of them builds separate component from the common codebase.
	// Another scenario is component per branch.
	repository, err := r.findPaCRepositoryForComponent(ctx, component)
	if err != nil {
		return "", err
	}
	if repository != nil {
		pacRepositoryOwnersNumber := len(repository.OwnerReferences)
		if err := controllerutil.SetOwnerReference(component, repository, r.Scheme); err != nil {
			log.Error(err, "failed to add owner reference to existing PaC repository", "PaCRepositoryName", repository.Name)
			return "", err
		}

		// Normalize legacy "gitea" provider type to "forgejo" (gitea is an alias for forgejo in PaC)
		gitProviderTypeUpdated := false
		if repository.Spec.GitProvider != nil && repository.Spec.GitProvider.Type == "gitea" {
			repository.Spec.GitProvider.Type = "forgejo"
			gitProviderTypeUpdated = true
		}

		repositorySettingsUpdated := false
		repositoryParamsUpdated := false
		gitProviderSecretUpdated := false

		// Recompute the desired GitProvider config (secret reference, or nil when the GitHub App is used)
		// to pick up a changed or cleared explicit scmSecret, or a switch to/from the GitHub App.
		desiredRepository, err := generatePACRepository(*component, pacConfig, repositorySettings, skipBuildsMap)
		if err != nil {
			return "", err
		}
		if !reflect.DeepEqual(repository.Spec.GitProvider, desiredRepository.Spec.GitProvider) {
			repository.Spec.GitProvider = desiredRepository.Spec.GitProvider
			gitProviderSecretUpdated = true
		}

		// Initialize Settings if nil
		if repository.Spec.Settings == nil {
			repository.Spec.Settings = &pacv1alpha1.Settings{}
		}
		// Initialize Gitlab if nil
		if repository.Spec.Settings.Gitlab == nil {
			repository.Spec.Settings.Gitlab = &pacv1alpha1.GitlabSettings{}
		}
		// Initialize Github if nil
		if repository.Spec.Settings.Github == nil {
			repository.Spec.Settings.Github = &pacv1alpha1.GithubSettings{}
		}

		if repositorySettings != nil {
			// update repository settings when changed
			if repositorySettings.CommentStrategy != repository.Spec.Settings.Github.CommentStrategy || repositorySettings.CommentStrategy != repository.Spec.Settings.Gitlab.CommentStrategy {
				repository.Spec.Settings.Github.CommentStrategy = repositorySettings.CommentStrategy
				repository.Spec.Settings.Gitlab.CommentStrategy = repositorySettings.CommentStrategy
				repositorySettingsUpdated = true
			}

			if !equalStringSlicesAsSet(repositorySettings.GithubAppTokenScopeRepos, repository.Spec.Settings.GithubAppTokenScopeRepos) {
				repository.Spec.Settings.GithubAppTokenScopeRepos = getUniqueStrings(repositorySettings.GithubAppTokenScopeRepos)
				repositorySettingsUpdated = true
			}
		} else {
			// clean repository settings when not provided
			if repository.Spec.Settings.Github.CommentStrategy != "" || repository.Spec.Settings.Gitlab.CommentStrategy != "" {
				repository.Spec.Settings.Github.CommentStrategy = ""
				repository.Spec.Settings.Gitlab.CommentStrategy = ""
				repositorySettingsUpdated = true
			}
			if len(repository.Spec.Settings.GithubAppTokenScopeRepos) > 0 {
				repository.Spec.Settings.GithubAppTokenScopeRepos = []string{}
				repositorySettingsUpdated = true
			}
		}

		if skipBuildsMap != nil {
			repositoryParamsUpdated = updatePaCRepositorySkipBuildsParams(repository, skipBuildsMap)
		}

		if (len(repository.OwnerReferences) > pacRepositoryOwnersNumber) || repositorySettingsUpdated || repositoryParamsUpdated || gitProviderTypeUpdated || gitProviderSecretUpdated {
			if err := r.Client.Update(ctx, repository); err != nil {
				log.Error(err, "failed to update existing PaC repository with component owner reference", "PaCRepositoryName", repository.Name)
				return "", err
			}
			log.Info("Added current component to owners of the PaC repository", "PaCRepositoryName", repository.Name, l.Action, l.ActionUpdate)
		} else {
			log.Info("Using existing PaC Repository object for the component", "PaCRepositoryName", repository.Name)
		}
		return repository.Name, nil
	}

	// This is the first Component that does PaC provision for the git repository
	repository, err = generatePACRepository(*component, pacConfig, repositorySettings, skipBuildsMap)
	if err != nil {
		return "", err
	}

	ns, err := r.getNamespace(ctx, component.Namespace)
	if err != nil {
		log.Error(err, "failed to get the component namespace for setting custom parameter.")
		return "", err
	}
	if val, ok := ns.Labels[konfluxWorkspaceNameLabel]; ok {
		pacRepoAddParamWorkspaceName(repository, val)
	} else {
		// TODO remove after only new model is used and old model is gone
		if val, ok := ns.Labels[appstudioWorkspaceNameLabelOldModel]; ok {
			pacRepoAddParamWorkspaceName(repository, val)
		}
	}

	existingRepository := &pacv1alpha1.Repository{}
	err = r.Client.Get(ctx, types.NamespacedName{Name: repository.Name, Namespace: repository.Namespace}, existingRepository)
	if err == nil {
		gitUrl := getGitRepoUrl(*component)

		if existingRepository.Spec.URL == gitUrl {
			return "", nil
		}
		// repository with the same name exists but with different git URL, add random string to repository name
		repository.ObjectMeta.Name = fmt.Sprintf("%s-%s", repository.ObjectMeta.Name, common.RandomString(5))
	}

	// create repository if not found or when found but with different URL
	if (err != nil && errors.IsNotFound(err)) || err == nil {
		if err := controllerutil.SetOwnerReference(component, repository, r.Scheme); err != nil {
			return "", err
		}
		if err := r.Client.Create(ctx, repository); err != nil {
			if strings.Contains(err.Error(), "repository already exist") {
				// PaC admission webhook denied creation of the PaC repository,
				// because PaC repository object that references the same git repository already exists.
				log.Info("An attempt to create second PaC Repository for the same git repository", "GitRepository", repository.Spec.URL, l.Action, l.ActionAdd, l.Audit, "true")
				return "", boerrors.NewBuildOpError(boerrors.EPaCDuplicateRepository, err)
			}

			if strings.Contains(err.Error(), "denied the request: failed to validate") || (strings.Contains(err.Error(), "denied request: Repository URL") && strings.Contains(err.Error(), "is not allowed on this cluster")) {
				// PaC admission webhook denied creation of the PaC repository,
				// because PaC repository object references not allowed git repository url.
				log.Info("An attempt to create PaC Repository for not allowed repository url", "GitRepository", repository.Spec.URL, l.Action, l.ActionAdd, l.Audit, "true")
				return "", boerrors.NewBuildOpError(boerrors.EPaCNotAllowedRepositoryUrl, err)
			}

			log.Error(err, "failed to create Component PaC repository object", l.Action, l.ActionAdd)
			return "", err
		}
		log.Info("Created PaC Repository object for the component", "RepositoryName", repository.ObjectMeta.Name)

	} else {
		log.Error(err, "failed to get Component PaC repository object", l.Action, l.ActionView)
		return "", err
	}

	return repository.Name, nil
}

// TODO remove after only new model is used and old model is gone
// nolint:dupl
func (r *ComponentBuildReconcilerOldModel) ensurePaCRepository(ctx context.Context, component *compapiv1alpha1.Component, pacConfig *corev1.Secret) (string, error) {
	log := ctrllog.FromContext(ctx)

	// Check multi component git repository scenario.
	// It's not possible to determine multi component git repository scenario by context directory field,
	// therefore it's required to do the check for all components.
	// For example, there are several dockerfiles in the same git repository
	// and each of them builds separate component from the common codebase.
	// Another scenario is component per branch.
	repository, err := r.findPaCRepositoryForComponent(ctx, component)
	if err != nil {
		return "", err
	}
	if repository != nil {
		pacRepositoryOwnersNumber := len(repository.OwnerReferences)
		if err := controllerutil.SetOwnerReference(component, repository, r.Scheme); err != nil {
			log.Error(err, "failed to add owner reference to existing PaC repository", "PaCRepositoryName", repository.Name)
			return "", err
		}

		// Normalize legacy "gitea" provider type to "forgejo" (gitea is an alias for forgejo in PaC)
		gitProviderTypeUpdated := false
		if repository.Spec.GitProvider != nil && repository.Spec.GitProvider.Type == "gitea" {
			repository.Spec.GitProvider.Type = "forgejo"
			gitProviderTypeUpdated = true
		}

		if (len(repository.OwnerReferences) > pacRepositoryOwnersNumber) || gitProviderTypeUpdated {
			if err := r.Client.Update(ctx, repository); err != nil {
				log.Error(err, "failed to update existing PaC repository with component owner reference", "PaCRepositoryName", repository.Name)
				return "", err
			}
			log.Info("Added current component to owners of the PaC repository", "PaCRepositoryName", repository.Name, l.Action, l.ActionUpdate)
		} else {
			log.Info("Using existing PaC Repository object for the component", "PaCRepositoryName", repository.Name)
		}
		return repository.Name, nil
	}

	// This is the first Component that does PaC provision for the git repository
	repository, err = generatePACRepositoryOldModel(*component, pacConfig)
	if err != nil {
		return "", err
	}

	ns, err := r.getNamespace(ctx, component.Namespace)
	if err != nil {
		log.Error(err, "failed to get the component namespace for setting custom parameter.")
		return "", err
	}
	if val, ok := ns.Labels[appstudioWorkspaceNameLabelOldModel]; ok {
		pacRepoAddParamWorkspaceNameOldModel(repository, val)
	} else {
		if val, ok := ns.Labels[konfluxWorkspaceNameLabel]; ok {
			pacRepoAddParamWorkspaceNameOldModel(repository, val)
		}
	}

	existingRepository := &pacv1alpha1.Repository{}
	err = r.Client.Get(ctx, types.NamespacedName{Name: repository.Name, Namespace: repository.Namespace}, existingRepository)
	if err == nil {
		gitUrl := getGitRepoUrlOldModel(*component)

		if existingRepository.Spec.URL == gitUrl {
			return "", nil
		}
		// repository with the same name exists but with different git URL, add random string to repository name
		repository.ObjectMeta.Name = fmt.Sprintf("%s-%s", repository.ObjectMeta.Name, common.RandomString(5))
	}

	// create repository if not found or when found but with different URL
	if (err != nil && errors.IsNotFound(err)) || err == nil {
		if err := controllerutil.SetOwnerReference(component, repository, r.Scheme); err != nil {
			return "", err
		}
		if err := r.Client.Create(ctx, repository); err != nil {
			if strings.Contains(err.Error(), "repository already exist") {
				// PaC admission webhook denied creation of the PaC repository,
				// because PaC repository object that references the same git repository already exists.
				log.Info("An attempt to create second PaC Repository for the same git repository", "GitRepository", repository.Spec.URL, l.Action, l.ActionAdd, l.Audit, "true")
				return "", boerrors.NewBuildOpError(boerrors.EPaCDuplicateRepository, err)
			}

			if strings.Contains(err.Error(), "denied the request: failed to validate") || (strings.Contains(err.Error(), "denied request: Repository URL") && strings.Contains(err.Error(), "is not allowed on this cluster")) {
				// PaC admission webhook denied creation of the PaC repository,
				// because PaC repository object references not allowed git repository url.
				log.Info("An attempt to create PaC Repository for not allowed repository url", "GitRepository", repository.Spec.URL, l.Action, l.ActionAdd, l.Audit, "true")
				return "", boerrors.NewBuildOpError(boerrors.EPaCNotAllowedRepositoryUrl, err)
			}

			log.Error(err, "failed to create Component PaC repository object", l.Action, l.ActionAdd)
			return "", err
		}
		log.Info("Created PaC Repository object for the component", "RepositoryName", repository.ObjectMeta.Name)

	} else {
		log.Error(err, "failed to get Component PaC repository object", l.Action, l.ActionView)
		return "", err
	}

	return repository.Name, nil
}

func (r *ComponentBuildReconciler) getNamespace(ctx context.Context, name string) (*corev1.Namespace, error) {
	ns := &corev1.Namespace{}
	err := r.Client.Get(ctx, types.NamespacedName{Name: name}, ns)
	if err == nil {
		return ns, nil
	} else {
		return nil, err
	}
}

// TODO remove after only new model is used and old model is gone
func (r *ComponentBuildReconcilerOldModel) getNamespace(ctx context.Context, name string) (*corev1.Namespace, error) {
	ns := &corev1.Namespace{}
	err := r.Client.Get(ctx, types.NamespacedName{Name: name}, ns)
	if err == nil {
		return ns, nil
	} else {
		return nil, err
	}
}

// pacRepoAddParamWorkspaceName adds custom parameter workspace name to a PaC repository.
// Existing parameter will be overridden.
func pacRepoAddParamWorkspaceName(repository *pacv1alpha1.Repository, workspaceName string) {
	var params []pacv1alpha1.Params
	// Before pipelines-as-code gets upgraded for application-service to the
	// version supporting custom parameters, this check must be taken.
	if repository.Spec.Params == nil {
		params = make([]pacv1alpha1.Params, 0)
	} else {
		params = *repository.Spec.Params
	}
	found := -1
	for i, param := range params {
		if param.Name == pacCustomParamKonfluxWorkspace {
			found = i
			break
		}
	}
	workspaceParam := pacv1alpha1.Params{
		Name:  pacCustomParamKonfluxWorkspace,
		Value: workspaceName,
	}
	if found >= 0 {
		params[found] = workspaceParam
	} else {
		params = append(params, workspaceParam)
	}
	repository.Spec.Params = &params
}

// pacRepoAddParamWorkspaceNameOldModel adds custom parameter workspace name to a PaC repository.
// Existing parameter will be overridden.
// TODO remove after only new model is used and old model is gone
func pacRepoAddParamWorkspaceNameOldModel(repository *pacv1alpha1.Repository, workspaceName string) {
	var params []pacv1alpha1.Params
	// Before pipelines-as-code gets upgraded for application-service to the
	// version supporting custom parameters, this check must be taken.
	if repository.Spec.Params == nil {
		params = make([]pacv1alpha1.Params, 0)
	} else {
		params = *repository.Spec.Params
	}
	found := -1
	for i, param := range params {
		if param.Name == pacCustomParamKonfluxWorkspaceOldModel {
			found = i
			break
		}
	}
	workspaceParam := pacv1alpha1.Params{
		Name:  pacCustomParamKonfluxWorkspaceOldModel,
		Value: workspaceName,
	}
	if found >= 0 {
		params[found] = workspaceParam
	} else {
		params = append(params, workspaceParam)
	}
	repository.Spec.Params = &params
}

// generatePACRepository creates configuration of Pipelines as Code repository object.
func generatePACRepository(component compv1alpha1.Component, config *corev1.Secret, repositorySettings *compv1alpha1.RepositorySettings, skipBuildsMap map[string]bool) (*pacv1alpha1.Repository, error) {
	gitProvider, err := getGitProvider(component)
	if err != nil {
		return nil, err
	}

	gitUrl := getGitRepoUrl(component)
	repositoryName, err := generatePaCRepositoryNameFromGitUrl(gitUrl)
	if err != nil {
		return nil, err
	}

	isAppUsed := common.IsPaCApplicationConfigured(gitProvider, config.Data)

	var gitProviderConfig *pacv1alpha1.GitProvider = nil
	if !isAppUsed {
		// Webhook is used
		gitProviderConfig = &pacv1alpha1.GitProvider{
			Secret: &pacv1alpha1.Secret{
				Name: config.Name,
				Key:  corev1.BasicAuthPasswordKey, // basic-auth secret type expected
			},
			WebhookSecret: &pacv1alpha1.Secret{
				Name: pipelinesAsCodeWebhooksSecretName,
				Key:  getWebhookSecretKeyForComponent(component),
			},
		}

		// gitProviderType is needed for incoming webhook handling
		gitProviderType := gitProvider
		gitProviderConfig.Type = gitProviderType

		var gitProviderUrl string
		if providerUrlFromAnnotation, configured := component.Annotations[GitProviderAnnotationURL]; configured {
			// Use git provider URL provided via the annotation.
			// Make sure that the url has protocol as it's required.
			if !strings.Contains(providerUrlFromAnnotation, "://") {
				gitProviderUrl = "https://" + providerUrlFromAnnotation
			} else {
				gitProviderUrl = providerUrlFromAnnotation
			}
		} else {
			// Get git provider URL from source URL.
			u, err := url.Parse(component.Spec.Source.GitURL)
			if err != nil {
				return nil, err
			}
			if u.Host == "github.com" || u.Host == "gitlab.com" {
				// Do not attempt to override working defaults
				gitProviderUrl = ""
			} else {
				gitProviderUrl = u.Scheme + "://" + u.Host
			}
		}
		gitProviderConfig.URL = gitProviderUrl
	}

	repository := &pacv1alpha1.Repository{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Repository",
			APIVersion: "pipelinesascode.tekton.dev/v1alpha1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      repositoryName,
			Namespace: component.Namespace,
		},
		Spec: pacv1alpha1.RepositorySpec{
			URL:         gitUrl,
			GitProvider: gitProviderConfig,
			Settings: &pacv1alpha1.Settings{
				Gitlab: &pacv1alpha1.GitlabSettings{},
				Github: &pacv1alpha1.GithubSettings{},
			},
		},
	}

	if repositorySettings != nil {
		if repositorySettings.CommentStrategy != "" {
			repository.Spec.Settings.Github.CommentStrategy = repositorySettings.CommentStrategy
			repository.Spec.Settings.Gitlab.CommentStrategy = repositorySettings.CommentStrategy
		}

		if len(repositorySettings.GithubAppTokenScopeRepos) > 0 {
			repository.Spec.Settings.GithubAppTokenScopeRepos = repositorySettings.GithubAppTokenScopeRepos
		}
	}

	if skipBuildsMap != nil {
		params := []pacv1alpha1.Params{}
		for revision, skipBuild := range skipBuildsMap {
			applyParamFilter := getPaCParamFilterForRevision(revision)
			params = append(params, pacv1alpha1.Params{Name: BuildsEnabledParamName, Value: strconv.FormatBool(!skipBuild), Filter: applyParamFilter})
		}
		repository.Spec.Params = &params
	}

	return repository, nil
}

// TODO remove after only new model is used and old model is gone
// generatePACRepositoryOldModel creates configuration of Pipelines as Code repository object.
func generatePACRepositoryOldModel(component compapiv1alpha1.Component, config *corev1.Secret) (*pacv1alpha1.Repository, error) {
	gitProvider, err := getGitProviderOldModel(component)
	if err != nil {
		return nil, err
	}

	gitUrl := getGitRepoUrlOldModel(component)
	repositoryName, err := generatePaCRepositoryNameFromGitUrl(gitUrl)
	if err != nil {
		return nil, err
	}

	isAppUsed := common.IsPaCApplicationConfigured(gitProvider, config.Data)

	var gitProviderConfig *pacv1alpha1.GitProvider = nil
	if !isAppUsed {
		// Webhook is used
		gitProviderConfig = &pacv1alpha1.GitProvider{
			Secret: &pacv1alpha1.Secret{
				Name: config.Name,
				Key:  corev1.BasicAuthPasswordKey, // basic-auth secret type expected
			},
			WebhookSecret: &pacv1alpha1.Secret{
				Name: pipelinesAsCodeWebhooksSecretName,
				Key:  getWebhookSecretKeyForComponentOldModel(component),
			},
		}

		// gitProviderType is needed for incoming webhook handling
		gitProviderType := gitProvider
		gitProviderConfig.Type = gitProviderType

		var gitProviderUrl string
		if providerUrlFromAnnotation, configured := component.Annotations[GitProviderAnnotationURL]; configured {
			// Use git provider URL provided via the annotation.
			// Make sure that the url has protocol as it's required.
			if !strings.Contains(providerUrlFromAnnotation, "://") {
				gitProviderUrl = "https://" + providerUrlFromAnnotation
			} else {
				gitProviderUrl = providerUrlFromAnnotation
			}
		} else {
			// Get git provider URL from source URL.
			u, err := url.Parse(component.Spec.Source.GitSource.URL)
			if err != nil {
				return nil, err
			}
			if u.Host == "github.com" || u.Host == "gitlab.com" {
				// Do not attempt to override working defaults
				gitProviderUrl = ""
			} else {
				gitProviderUrl = u.Scheme + "://" + u.Host
			}
		}
		gitProviderConfig.URL = gitProviderUrl
	}

	repository := &pacv1alpha1.Repository{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Repository",
			APIVersion: "pipelinesascode.tekton.dev/v1alpha1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      repositoryName,
			Namespace: component.Namespace,
		},
		Spec: pacv1alpha1.RepositorySpec{
			URL:         gitUrl,
			GitProvider: gitProviderConfig,
			Settings: &pacv1alpha1.Settings{
				Gitlab: &pacv1alpha1.GitlabSettings{},
				Github: &pacv1alpha1.GithubSettings{},
			},
		},
	}

	return repository, nil
}

// cleanupPaCRepositoryIncomingsAndSkipBuildParams cleans up incomings and skip build params in Repository
func (r *ComponentBuildReconciler) cleanupPaCRepositoryIncomingsAndSkipBuildParams(ctx context.Context, component *compv1alpha1.Component) error {
	log := ctrllog.FromContext(ctx)

	repository, err := r.findPaCRepositoryForComponent(ctx, component)
	if err != nil {
		return err
	}

	if repository == nil {
		return nil
	}

	// List all components in the namespace
	componentList := &compv1alpha1.ComponentList{}
	if err := r.Client.List(ctx, componentList, &client.ListOptions{Namespace: component.Namespace}); err != nil {
		log.Error(err, "failed to list Components", l.Action, l.ActionView)
		return err
	}
	// TODO remove after only new model is used and old model is gone
	componentListOld := &compapiv1alpha1.ComponentList{}
	if err := r.Client.List(ctx, componentListOld, &client.ListOptions{Namespace: component.Namespace}); err != nil {
		log.Error(err, "failed to list Components", l.Action, l.ActionView)
		return err
	}

	repoUrl := getGitRepoUrl(*component)

	// Collect unique revisions from all components using the same repository
	usedRevisions := make([]string, 0)
	for _, comp := range componentList.Items {
		// Skip components marked for removal
		if comp.DeletionTimestamp != nil {
			continue
		}
		compRepoUrl := getGitRepoUrl(comp)
		if compRepoUrl == repoUrl {
			// Collect revisions from Status.Versions
			for _, version := range comp.Status.Versions {
				if !slices.Contains(usedRevisions, version.Revision) {
					usedRevisions = append(usedRevisions, version.Revision)
				}
			}
		}
	}
	// TODO remove after only new model is used and old model is gone
	for _, comp := range componentListOld.Items {
		// Skip components marked for removal
		if comp.DeletionTimestamp != nil {
			continue
		}
		compRepoUrl := getGitRepoUrlOldModel(comp)
		if compRepoUrl == repoUrl && comp.Spec.Source.GitSource.Revision != "" {
			if !slices.Contains(usedRevisions, comp.Spec.Source.GitSource.Revision) {
				usedRevisions = append(usedRevisions, comp.Spec.Source.GitSource.Revision)
			}
		}
	}

	incomingSecretName := getPaCIncomingSecretName(repository.Name)

	// Consolidate multiple incoming entries into a single entry
	// Use dummy revision if no revisions exist (it will be removed when we update Targets anyway)
	dummyRevision := "dummy"
	if len(usedRevisions) > 0 {
		dummyRevision = usedRevisions[0]
	}
	// Ignore return value - we don't care if incomings changed, we just want to consolidate multiple entries into a single entry
	_ = updateIncoming(repository, incomingSecretName, pacIncomingSecretKey, dummyRevision)

	updateRequired := false
	// Update repository incomings to only include used revisions
	if repository.Spec.Incomings != nil && len(*repository.Spec.Incomings) > 0 {
		// updateIncoming was called above to ensure there's only one entry, so we can safely access index [0]
		// Set targets to used revisions (can be empty slice)
		(*repository.Spec.Incomings)[0].Targets = usedRevisions
		updateRequired = true
	}

	// update params and remove skip builds params for unused revisions
	if repository.Spec.Params != nil && len(*repository.Spec.Params) > 0 {
		newParams := []pacv1alpha1.Params{}
		for _, param := range *repository.Spec.Params {
			// param isn't for skip build keep it
			if param.Name != BuildsEnabledParamName {
				newParams = append(newParams, param)
				continue
			}
			// check if filter matches existing branch, when it does keep it, otherwise skip it
			filterMatched := false
			for _, revision := range usedRevisions {
				applyParamFilter := getPaCParamFilterForRevision(revision)
				if param.Filter == applyParamFilter {
					newParams = append(newParams, param)
					filterMatched = true
					break
				}

			}
			if !filterMatched {
				updateRequired = true
			}
		}
		repository.Spec.Params = &newParams
	}

	if updateRequired {
		if err := r.Client.Update(ctx, repository); err != nil {
			log.Error(err, "failed to update PaC repository incomings and skip build params", "PaCRepositoryName", repository.Name)
			return err
		}
		log.Info("Updated incomings and skip build params in the PaC repository", "PaCRepositoryName", repository.Name, "Targets", usedRevisions, l.Action, l.ActionUpdate)
	}
	return nil
}

// TODO remove after only new model is used and old model is gone
// cleanupPaCRepositoryIncomingsOldModel is cleaning up incomings in Repository
// for unprovisioned component, and also removes incoming secret when no longer required
func (r *ComponentBuildReconcilerOldModel) cleanupPaCRepositoryIncomingsOldModel(ctx context.Context, component *compapiv1alpha1.Component, baseBranch string) error {
	log := ctrllog.FromContext(ctx)

	repository, err := r.findPaCRepositoryForComponent(ctx, component)
	if err != nil {
		return err
	}

	// repository is used to construct incoming secret name
	if repository == nil {
		return nil
	}

	componentList := &compapiv1alpha1.ComponentList{}
	if err := r.Client.List(ctx, componentList, &client.ListOptions{Namespace: component.Namespace}); err != nil {
		log.Error(err, "failed to list Components", l.Action, l.ActionView)
		return err
	}
	componentListNew := &compv1alpha1.ComponentList{}
	if err := r.Client.List(ctx, componentListNew, &client.ListOptions{Namespace: component.Namespace}); err != nil {
		log.Error(err, "failed to list Components", l.Action, l.ActionView)
		return err
	}

	repoUrl := getGitRepoUrlOldModel(*component)

	usedRevisions := make([]string, 0)
	for _, comp := range componentList.Items {
		// Skip components marked for removal
		if comp.DeletionTimestamp != nil {
			continue
		}
		compRepoUrl := getGitRepoUrlOldModel(comp)
		if compRepoUrl == repoUrl {
			compRevision := comp.Spec.Source.GitSource.Revision
			if compRevision == "" {
				compRevision = baseBranch
			}
			if !slices.Contains(usedRevisions, compRevision) {
				usedRevisions = append(usedRevisions, compRevision)
			}
		}
	}
	for _, comp := range componentListNew.Items {
		// Skip components marked for removal
		if comp.DeletionTimestamp != nil {
			continue
		}
		compRepoUrl := getGitRepoUrl(comp)
		if compRepoUrl == repoUrl {
			// Collect revisions from Status.Versions
			for _, version := range comp.Status.Versions {
				if !slices.Contains(usedRevisions, version.Revision) {
					usedRevisions = append(usedRevisions, version.Revision)
				}
			}
		}
	}

	incomingSecretName := getPaCIncomingSecretName(repository.Name)

	// Consolidate multiple incoming entries into a single entry
	// Use dummy revision if no revisions exist (it will be removed when we update Targets anyway)
	dummyRevision := "dummy"
	if len(usedRevisions) > 0 {
		dummyRevision = usedRevisions[0]
	}
	// Ignore return value - we don't care if incomings changed, we just want to consolidate multiple entries into a single entry
	_ = updateIncoming(repository, incomingSecretName, pacIncomingSecretKey, dummyRevision)

	updateRequired := false
	// Update repository incomings to only include used revisions
	if repository.Spec.Incomings != nil && len(*repository.Spec.Incomings) > 0 {
		// updateIncoming was called above to ensure there's only one entry, so we can safely access index [0]
		// Set targets to used revisions (can be empty slice)
		(*repository.Spec.Incomings)[0].Targets = usedRevisions
		updateRequired = true
	}

	if updateRequired {
		if err := r.Client.Update(ctx, repository); err != nil {
			log.Error(err, "failed to update existing PaC repository with incomings", "PaCRepositoryName", repository.Name)
			return err
		}
		log.Info("Updated incomings in the PaC repository", "PaCRepositoryName", repository.Name, l.Action, l.ActionUpdate)
	}
	return nil
}

// updateIncoming updates incomings in repository, adds new incoming for provided branch with incoming secret
// if repository contains multiple incoming entries, it will merge them to one, and combine Targets and add incoming secret to incoming
// if repository contains one incoming entry, it will add new target and add incoming secret to incoming
// if repository doesn't have any incoming entry, it will add new incoming entry with target and add incoming secret to incoming
// Returns bool, indicating if incomings in repository was updated or not.
// nolint:unparam // pacIncomingSecretKey is a parameter for generalization.
func updateIncoming(repository *pacv1alpha1.Repository, incomingSecretName string, pacIncomingSecretKey string, targetBranch string) bool {
	foundSecretName := false
	foundTarget := false
	multiple_incomings := false
	all_targets := []string{}
	foundParam := false

	if repository.Spec.Incomings != nil {
		if len(*repository.Spec.Incomings) > 1 {
			multiple_incomings = true
		}

		for idx, key := range *repository.Spec.Incomings {
			if multiple_incomings { // for multiple incomings gather all targets
				for _, target := range key.Targets {
					all_targets = append(all_targets, target)
					if target == targetBranch {
						foundTarget = true
					}
				}
			} else { // for single incoming add target & secret if missing
				for _, target := range key.Targets {
					if target == targetBranch {
						foundTarget = true
						break
					}
				}

				for _, param := range key.Params {
					if param == "source_url" {
						foundParam = true
						break
					}
				}

				if !foundParam {
					(*repository.Spec.Incomings)[idx].Params = append((*repository.Spec.Incomings)[idx].Params, "source_url")
				}

				// add missing target branch
				if !foundTarget {
					(*repository.Spec.Incomings)[idx].Targets = append((*repository.Spec.Incomings)[idx].Targets, targetBranch)
				}

				if key.Secret.Name == incomingSecretName {
					foundSecretName = true
				} else {
					(*repository.Spec.Incomings)[idx].Secret = pacv1alpha1.Secret{Name: incomingSecretName, Key: pacIncomingSecretKey}
				}
			}
		}

		// combine multiple incomings into one and add secret
		if multiple_incomings {
			if !foundTarget {
				all_targets = append(all_targets, targetBranch)
			}
			incoming := []pacv1alpha1.Incoming{{Type: "webhook-url",
				Secret:  pacv1alpha1.Secret{Name: incomingSecretName, Key: pacIncomingSecretKey},
				Targets: all_targets,
				Params:  []string{"source_url"}}}
			repository.Spec.Incomings = &incoming
		}
	} else {
		// create incomings when missing
		incoming := []pacv1alpha1.Incoming{{Type: "webhook-url",
			Secret:  pacv1alpha1.Secret{Name: incomingSecretName, Key: pacIncomingSecretKey},
			Targets: []string{targetBranch},
			Params:  []string{"source_url"}}}
		repository.Spec.Incomings = &incoming
	}

	return multiple_incomings || !(foundSecretName && foundTarget) || !foundParam
}

// generatePaCRepositoryNameFromGitUrl parses a URL string, extracts the host and path, sanitizes it, and ensures it's not longer than 230 characters
func generatePaCRepositoryNameFromGitUrl(urlStr string) (string, error) {
	// Parse the URL
	u, err := url.Parse(urlStr)
	if err != nil {
		return "", err
	}

	// Convert to lowercase and combine host and path
	sanitized := strings.ToLower(u.Host + u.Path)

	// Replace slashes with hyphens
	sanitized = strings.ReplaceAll(sanitized, "/", "-")

	// Replace dots with hyphens
	sanitized = strings.ReplaceAll(sanitized, ".", "-")

	// Replace invalid characters with hyphens, keep only alphanumeric and hyphens
	reg := regexp.MustCompile(`[^a-z0-9\-]`)
	sanitized = reg.ReplaceAllString(sanitized, "-")

	// Remove duplicated hyphens
	dupHyphensReg := regexp.MustCompile(`-+`)
	sanitized = dupHyphensReg.ReplaceAllString(sanitized, "-")

	// Remove leading/trailing hyphens
	sanitized = strings.Trim(sanitized, "-")

	// Ensure length is not bigger than 230 chars
	if len(sanitized) > 230 {
		sanitized = sanitized[:220] + "-" + common.RandomString(10)
	}

	return sanitized, nil
}

// getPaCParamFilterForRevision returns PaC param filter for given revision
func getPaCParamFilterForRevision(revision string) string {
	return fmt.Sprintf("%s == '%s'", PacTargetBranchFilterKey, revision)
}
