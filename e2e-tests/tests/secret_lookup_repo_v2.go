package e2e

import (
	"fmt"
	"time"

	"github.com/devfile/library/v2/pkg/util"
	applicationApi "github.com/konflux-ci/application-api/api/konflux/v1alpha1"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/clients/git"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/constants"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/framework"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/utils"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/utils/buildutils"
	. "github.com/onsi/ginkgo/v2" //nolint:staticcheck
	. "github.com/onsi/gomega"    //nolint:staticcheck
	pipeline "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = framework.BuildSuiteDescribe("Build service E2E tests", Label("build-service"), func() {

	var f *framework.Framework
	var err error
	defer GinkgoRecover()
	var gitClient git.Client

	gitProviderEntries := GetEnabledProviderEntriesV2()
	DescribeTableSubtree("test git provider", Label("secret-lookup-repo"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("repo specific secret", Ordered, func() {
			var testNamespace, componentName, imageRepositoryName string
			var testRepoName, testRepoUrl, pacSecretName string
			var firstVersionName, firstVersionPacBranchName string
			var plr *pipeline.PipelineRun
			var gitProviderAnnotation map[string]string

			BeforeAll(func() {
				f, err = framework.NewFramework(utils.GetGeneratedNamespace(constants.BuildServiceE2ETestNamespacePrefix))
				Expect(err).NotTo(HaveOccurred())

				// Setup gitClient, do initialization and create build secret
				gitClient, err = f.AsKubeAdmin.CommonController.GitClients.Get(gitProvider)
				Expect(err).NotTo(HaveOccurred())

				pacSecretName = fmt.Sprintf("%s-pac-secret", gitPrefix)

				switch gitProvider {
				case git.GitHubProvider:
					githubToken := utils.GetEnv(constants.GITHUB_TOKEN_ENV, "")
					// Use the github org without the PaC GitHub application installed, so that the build secret is used
					githubClient, ok := gitClient.(*git.GitHubClient)
					Expect(ok).To(BeTrue(), "failed to get github client")
					githubClient.UpdateGithubOrg(noAppOrgName)
					testRepoName = fmt.Sprintf("%s-%s", constants.SampleAppTestRepoName, util.GenerateRandomString(4))
					err = gitClient.ForkRepository(constants.SampleAppTestRepoName, testRepoName)
					Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to fork repository: %s", testRepoName))
					testRepoUrl = fmt.Sprintf(githubUrlFormat, noAppOrgName, testRepoName)
					secretAnnotations := map[string]string{"appstudio.redhat.com/scm.repository": fmt.Sprintf("%s/%s", noAppOrgName, testRepoName)}
					err = buildutils.CreateBuildSecret(f, pacSecretName, secretAnnotations, githubToken, "github.com")
					Expect(err).ShouldNot(HaveOccurred(), "failed to create org wide build secret")
				case git.GitLabProvider:
					gitlabToken := utils.GetEnv(constants.GITLAB_BOT_TOKEN_ENV, "")
					clonedRepoName := fmt.Sprintf("%s-%s", constants.SampleAppTestRepoName, util.GenerateRandomString(4))
					testRepoName = fmt.Sprintf("%s/%s", gitlabOrg, clonedRepoName)
					err = gitClient.ForkRepository(fmt.Sprintf("%s/%s", gitlabOrg, constants.SampleAppTestRepoName), testRepoName)
					Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to fork repository: %s", testRepoName))
					testRepoUrl = fmt.Sprintf(gitlabUrlFormat, testRepoName)
					secretAnnotations := map[string]string{"appstudio.redhat.com/scm.repository": fmt.Sprintf("%s", testRepoName)}
					err = buildutils.CreateBuildSecret(f, pacSecretName, secretAnnotations, gitlabToken, "gitlab.com")
					Expect(err).ShouldNot(HaveOccurred(), "failed to create org wide build secret")
				case git.ForgejoProvider:
					forgejoToken := utils.GetEnv(constants.CODEBERG_BOT_TOKEN_ENV, "")
					clonedRepoName := fmt.Sprintf("%s-%s", constants.SampleAppTestRepoName, util.GenerateRandomString(4))
					testRepoName = fmt.Sprintf("%s/%s", forgejoOrg, clonedRepoName)
					err = gitClient.ForkRepository(fmt.Sprintf("%s/%s", forgejoOrg, constants.SampleAppTestRepoName), testRepoName)
					Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to fork repository: %s", testRepoName))
					testRepoUrl = fmt.Sprintf(forgejoUrlFormat, testRepoName)
					secretAnnotations := map[string]string{"appstudio.redhat.com/scm.repository": fmt.Sprintf("%s", testRepoName)}
					err = buildutils.CreateBuildSecret(f, pacSecretName, secretAnnotations, forgejoToken, "codeberg.org")
					Expect(err).ShouldNot(HaveOccurred(), "failed to create org wide build secret")
				default:
					Fail("Unknown Git Provider")
				}

				testNamespace = f.TestNamespace
				componentName = fmt.Sprintf("%s-%s", "test-comp", util.GenerateRandomString(6))
				imageRepositoryName = "image-repository-" + util.GenerateRandomString(4)

				firstVersionName = "latest"
				firstVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, firstVersionName)

				if gitProvider == git.ForgejoProvider {
					gitProviderAnnotation = map[string]string{"git-provider": "forgejo"}
				}

			})
			AfterAll(func() {
				if !CurrentSpecReport().Failed() {
					Expect(f.AsKubeAdmin.CommonController.DeleteComponent(componentName, testNamespace)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete component %s", componentName))
					Expect(f.AsKubeAdmin.CommonController.DeleteImageRepositoryCR(imageRepositoryName, testNamespace)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete imagerepository %s", imageRepositoryName))
					Expect(gitClient.DeleteRepositoryIfExists(testRepoName)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete repository: %s", testRepoName))
				}
			})
			It("component is created successfully", func() {
				// Create the component
				componentObject := &applicationApi.Component{
					ObjectMeta: metav1.ObjectMeta{
						Name:        componentName,
						Namespace:   testNamespace,
						Annotations: gitProviderAnnotation,
					},
					Spec: applicationApi.ComponentSpec{
						Source: applicationApi.ComponentSource{
							GitURL: testRepoUrl,
							Versions: []applicationApi.ComponentVersion{
								{
									Name:           firstVersionName,
									Revision:       constants.SampleAppTestRivision,
									Context:        constants.SampleAppTestContextDir,
									DockerfilePath: constants.TestDockerFilePath,
								},
							},
						},
						Actions: applicationApi.ComponentActions{
							CreateConfiguration: applicationApi.ComponentCreatePipelineConfiguration{
								AllVersions: true,
							},
						},
						DefaultBuildPipeline: &applicationApi.ComponentBuildPipeline{
							PullAndPush: &applicationApi.PipelineDefinition{
								PipelineSpecFromBundle: &applicationApi.PipelineSpecFromBundle{
									Name:   string(constants.DockerBuildOciTAMin),
									Bundle: "latest",
								},
							},
						},
					},
				}
				_, err = f.AsKubeAdmin.CommonController.CreateComponent(componentObject)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create component: %s", componentName))
			})
			It("image repository is created successfully", func() {
				_, err = f.AsKubeAdmin.CommonController.CreateImageRepositoryCR(imageRepositoryName, testNamespace, "public", "", componentName, true, false)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create image repository cr: %q", imageRepositoryName))

				// Wait for image repository to be ready
				err = f.AsKubeAdmin.CommonController.WaitForImageRepositoryToBeReady(imageRepositoryName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while waiting for image repository %q to be ready", imageRepositoryName))
			})
			It("check component version onboarding status", func() {
				// Wait for component first version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, firstVersionName))
			})
			It("should lead to a PaC onboarding PR creation", func() {
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == firstVersionPacBranchName {
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", firstVersionPacBranchName, testRepoName))
			})
			It("triggers a PipelineRun", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", "", constants.SampleAppTestRivision, "")
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for the component %s/%s\n", testNamespace, componentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*10, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, componentName))
			})
			It("check repository object has correct secret reference", func() {
				repositoryObj, err := f.AsKubeAdmin.CommonController.GetRepositoryOwnedByComponent(componentName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(repositoryObj.Spec.GitProvider.Secret.Name).To(Equal(pacSecretName), "secret name in repository does not match")
			})
		})
	}, gitProviderEntries)
})
