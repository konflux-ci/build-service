package e2e

import (
	"fmt"
	"os"
	"strings"

	"github.com/devfile/library/v2/pkg/util"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/clients/git"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/constants"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/framework"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/utils"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/utils/buildutils"
	. "github.com/onsi/ginkgo/v2" //nolint:staticcheck
	. "github.com/onsi/gomega"    //nolint:staticcheck
)

const (
	// E2E_GIT_PROVIDERS_ENV controls which git providers to run tests against.
	// Comma-separated list of provider prefixes: "gh,gl,fj" or "gh" or "gl,fj"
	// If not set or empty, all registered providers will be used.
	// Examples:
	//   E2E_GIT_PROVIDERS=gh           -> only GitHub
	//   E2E_GIT_PROVIDERS=gl           -> only GitLab
	//   E2E_GIT_PROVIDERS=gh,gl        -> GitHub and GitLab
	//   E2E_GIT_PROVIDERS=gh,gl,fj     -> all three (GitHub, GitLab, Forgejo)
	//   E2E_GIT_PROVIDERS=""           -> all registered providers (default)
	E2E_GIT_PROVIDERS_ENV_V2 = "E2E_GIT_PROVIDERS"
)

// GitProviderConfig holds all provider-specific configuration
type GitProviderConfigV2 struct {
	// Provider identifier
	Provider git.GitProvider

	// Prefix used for component names (e.g., "gh", "gl", "fj")
	Prefix string

	// LabelName is the Ginkgo label used for --label-filter (e.g., "github", "gitlab", "forgejo")
	LabelName string

	// TokenEnvVar is the environment variable name for the provider token
	TokenEnvVar string

	// SecretName is the name of the build secret to create for this provider
	SecretName string

	// Organization/group name for repositories
	Org string

	// CreateClient is a function that creates the git client for this provider
	CreateClient func(f *framework.Framework) git.Client

	// SetupBuildSecret is an optional function to setup provider-specific build secrets
	// Returns nil if no secret setup is needed
	SetupBuildSecret func(f *framework.Framework) error

	SourceRepoToClone func(sampleRepoName string) string

	// BuildTargetRepoName builds the target repository name/path for forking
	BuildTargetRepoName func(sampleRepoName string) string

	// BuildTargetRepoURL builds the full URL for the target repository
	BuildTargetRepoURL func(org, sampleRepoName string) string
}

// GitProviderRegistry holds all registered git provider configurations
var GitProviderRegistryV2 = map[git.GitProvider]*GitProviderConfigV2{}

// RegisterGitProvider registers a git provider configuration
func RegisterGitProviderV2(config *GitProviderConfigV2) {
	GitProviderRegistryV2[config.Provider] = config
}

// GetGitProviderConfig returns the configuration for a given provider
func GetGitProviderConfigV2(provider git.GitProvider) (*GitProviderConfigV2, error) {
	config, exists := GitProviderRegistryV2[provider]
	if !exists {
		return nil, fmt.Errorf("git provider %v is not registered", provider)
	}
	return config, nil
}

// GetRegisteredProviderEntries returns all registered providers as Ginkgo table entries
// This can be used directly in DescribeTableSubtree.
// Each entry includes a Label matching the provider name (e.g., "github", "gitlab")
// so that --label-filter works correctly for provider-based filtering.
func GetRegisteredProviderEntriesV2() []TableEntry {
	var entries []TableEntry
	for provider, config := range GitProviderRegistryV2 {
		entries = append(entries, Entry(config.Prefix, Label(config.LabelName), provider, config.Prefix))
	}
	return entries
}

// GetEnabledProviderEntries returns only the enabled providers based on E2E_GIT_PROVIDERS env var.
// This allows controlling test volume through environment configuration.
//
// Usage in tests:
//
//	DescribeTableSubtree("test PaC component build", func(gitProvider git.GitProvider, gitPrefix string) {
//	    // test code
//	}, GetEnabledProviderEntries()...)
//
// Environment variable examples:
//   - E2E_GIT_PROVIDERS=gh          -> only GitHub tests run
//   - E2E_GIT_PROVIDERS=gl          -> only GitLab tests run
//   - E2E_GIT_PROVIDERS=gh,gl       -> both GitHub and GitLab
//   - E2E_GIT_PROVIDERS=gh,gl,fj    -> all three providers
//   - E2E_GIT_PROVIDERS="" or unset -> all registered providers (default)
func GetEnabledProviderEntriesV2() []TableEntry {
	enabledProviders := getEnabledProviderPrefixesV2()

	var entries []TableEntry
	for provider, config := range GitProviderRegistryV2 {
		if isProviderEnabledV2(config.Prefix, enabledProviders) {
			entries = append(entries, Entry(config.Prefix, Label(config.LabelName), provider, config.Prefix))
		}
	}

	// If no entries matched (e.g., typo in env var), return all as fallback
	if len(entries) == 0 {
		return GetRegisteredProviderEntriesV2()
	}

	return entries
}

// getEnabledProviderPrefixes parses the E2E_GIT_PROVIDERS environment variable
// Returns nil if not set (meaning all providers are enabled)
func getEnabledProviderPrefixesV2() []string {
	envValue := os.Getenv(E2E_GIT_PROVIDERS_ENV_V2)
	if envValue == "" {
		return nil // all providers enabled
	}

	var prefixes []string
	for _, p := range strings.Split(envValue, ",") {
		trimmed := strings.TrimSpace(strings.ToLower(p))
		if trimmed != "" {
			prefixes = append(prefixes, trimmed)
		}
	}
	return prefixes
}

// isProviderEnabled checks if a provider prefix is in the enabled list
// If enabledList is nil, all providers are considered enabled
func isProviderEnabledV2(prefix string, enabledList []string) bool {
	if enabledList == nil {
		return true // all enabled
	}
	prefix = strings.ToLower(prefix)
	for _, enabled := range enabledList {
		if enabled == prefix {
			return true
		}
	}
	return false
}

// IsProviderEnabled is a public helper to check if a specific provider is enabled
// Useful for conditional test setup or skip logic
func IsProviderEnabledV2(provider git.GitProvider) bool {
	config, exists := GitProviderRegistryV2[provider]
	if !exists {
		return false
	}
	return isProviderEnabledV2(config.Prefix, getEnabledProviderPrefixesV2())
}

func init() {
	// Register GitHub provider
	RegisterGitProviderV2(&GitProviderConfigV2{
		Provider:    git.GitHubProvider,
		Prefix:      "gh",
		LabelName:   "github",
		TokenEnvVar: "GITHUB_TOKEN",
		SecretName:  "",
		Org:         githubOrg,

		CreateClient: func(f *framework.Framework) git.Client {
			ghClient, err := f.AsKubeAdmin.CommonController.GitClients.Get(git.GitHubProvider)
			if err != nil {
				fmt.Printf("failed to get github client with error: %v", err)
			}
			return ghClient
		},

		SetupBuildSecret: nil, // GitHub doesn't need special secret setup in this context

		SourceRepoToClone: func(sampleRepoName string) string {
			return sampleRepoName
		},

		BuildTargetRepoName: func(sampleRepoName string) string {
			return sampleRepoName + "-" + util.GenerateRandomString(6)
		},

		BuildTargetRepoURL: func(org, sampleRepoName string) string {
			return fmt.Sprintf(githubUrlFormat, org, sampleRepoName)
		},
	})

	// Register GitLab provider
	RegisterGitProviderV2(&GitProviderConfigV2{
		Provider:    git.GitLabProvider,
		Prefix:      "gl",
		LabelName:   "gitlab",
		TokenEnvVar: constants.GITLAB_BOT_TOKEN_ENV,
		SecretName:  "gitlab-pac-secret",
		Org:         gitlabOrg,

		CreateClient: func(f *framework.Framework) git.Client {
			glClient, err := f.AsKubeAdmin.CommonController.GitClients.Get(git.GitLabProvider)
			if err != nil {
				fmt.Printf("failed to get gitlab client with error: %v", err)
			}
			return glClient
		},

		SetupBuildSecret: func(f *framework.Framework) error {
			gitlabToken := utils.GetEnv(constants.GITLAB_BOT_TOKEN_ENV, "")
			if gitlabToken == "" {
				return fmt.Errorf("GitLab token environment variable %s is not set", constants.GITLAB_BOT_TOKEN_ENV)
			}
			secretAnnotations := map[string]string{}
			return buildutils.CreateBuildSecret(f, "gitlab-pac-secret", secretAnnotations, gitlabToken, "gitlab.com")
		},

		SourceRepoToClone: func(sampleRepoName string) string {
			return fmt.Sprintf("%s/%s", gitlabOrg, sampleRepoName)
		},

		BuildTargetRepoName: func(sampleRepoName string) string {
			return fmt.Sprintf("%s/%s", gitlabOrg, sampleRepoName+"-"+util.GenerateRandomString(6))
		},

		BuildTargetRepoURL: func(org, repoName string) string {
			return fmt.Sprintf(gitlabUrlFormat, repoName)
		},
	})

	RegisterGitProviderV2(&GitProviderConfigV2{
		Provider:    git.ForgejoProvider,
		Prefix:      "fj",
		LabelName:   "forgejo",
		TokenEnvVar: constants.CODEBERG_BOT_TOKEN_ENV,
		SecretName:  "forgejo-pac-secret",
		Org:         forgejoOrg,

		CreateClient: func(f *framework.Framework) git.Client {
			fjClient, err := f.AsKubeAdmin.CommonController.GitClients.Get(git.ForgejoProvider)
			if err != nil {
				fmt.Printf("failed to get forgejo client with error: %v", err)
			}
			return fjClient
		},

		SetupBuildSecret: func(f *framework.Framework) error {
			forgejoToken := utils.GetEnv(constants.CODEBERG_BOT_TOKEN_ENV, "")
			if forgejoToken == "" {
				return fmt.Errorf("forgejo token environment variable %s is not set", constants.CODEBERG_BOT_TOKEN_ENV)
			}
			secretAnnotations := map[string]string{}
			return buildutils.CreateBuildSecret(f, "forgejo-pac-secret", secretAnnotations, forgejoToken, "codeberg.org")
		},

		SourceRepoToClone: func(sampleRepoName string) string {
			return fmt.Sprintf("%s/%s", forgejoOrg, sampleRepoName)
		},

		BuildTargetRepoName: func(sampleRepoName string) string {
			return fmt.Sprintf("%s/%s", forgejoOrg, sampleRepoName+"-"+util.GenerateRandomString(6))
		},

		BuildTargetRepoURL: func(org, repoName string) string {
			return fmt.Sprintf(forgejoUrlFormat, repoName)
		},
	})
}

// SetupGitProviderWithConfigV2 sets up a git provider using the registry configuration
// Returns: git client, target repo URL, target repo name/path
func SetupGitProviderWithConfigV2(f *framework.Framework, provider git.GitProvider, sampleRepoName string) (git.Client, string, string) {
	config, err := GetGitProviderConfigV2(provider)
	Expect(err).ShouldNot(HaveOccurred(), "Failed to get git provider config")

	// Create the git client
	gitClient := config.CreateClient(f)

	// Setup build secret if needed
	if config.SetupBuildSecret != nil {
		// First verify token is available
		token := utils.GetEnv(config.TokenEnvVar, "")
		Expect(token).ShouldNot(BeEmpty(), fmt.Sprintf("%s token environment variable %s is not set", config.Prefix, config.TokenEnvVar))

		err := config.SetupBuildSecret(f)
		Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("Failed to setup build secret for %s", config.Prefix))
	}

	// target repo name and URL
	targetRepoName := config.BuildTargetRepoName(sampleRepoName)
	targetRepoURL := config.BuildTargetRepoURL(config.Org, targetRepoName)

	// Fork the repository
	sourceRepo := config.SourceRepoToClone(sampleRepoName)
	err = gitClient.ForkRepository(sourceRepo, targetRepoName)
	Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("Failed to fork repository for %s", config.Prefix))

	return gitClient, targetRepoName, targetRepoURL
}
