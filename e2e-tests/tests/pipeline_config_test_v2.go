package e2e

import (
	"fmt"
	"strings"
	"time"

	"github.com/devfile/library/v2/pkg/util"
	applicationApi "github.com/konflux-ci/application-api/api/konflux/v1alpha1"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/clients/git"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/constants"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/framework"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/utils"
	. "github.com/onsi/ginkgo/v2" //nolint:staticcheck
	. "github.com/onsi/gomega"    //nolint:staticcheck
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = framework.BuildSuiteDescribe("Build service E2E tests", Label("build-service"), func() {

	var f *framework.Framework
	var err error
	defer GinkgoRecover()
	var gitClient git.Client

	gitProviderEntries := GetEnabledProviderEntriesV2()
	DescribeTableSubtree("test pipeline config", Label("pipeline-config"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("component onboarding", Ordered, func() {
			var testNamespace, componentName, imageRepositoryName string
			var testRepoName, testRepoUrl string
			var firstVersionName, secondVersionName, thirdVersionName, forthVersionName string
			var firstVersionPacBranchName, secondVersionPacBranchName, thirdVersionPacBranchName, forthVersionPacBranchName string
			var gitProviderAnnotation map[string]string
			var nonExistentPullAndPushPipeline string
			var validBuildPipeline, wrongBuildPipelineRef applicationApi.ComponentBuildPipeline

			BeforeAll(func() {
				f, err = framework.NewFramework(utils.GetGeneratedNamespace(constants.BuildServiceE2ETestNamespacePrefix))
				Expect(err).NotTo(HaveOccurred())
				gitClient, testRepoName, testRepoUrl = SetupGitProviderWithConfigV2(f, gitProvider, constants.SampleAppTestRepoName)

				testNamespace = f.TestNamespace
				componentName = fmt.Sprintf("%s-%s", "test-comp", util.GenerateRandomString(6))
				imageRepositoryName = "image-repository-" + util.GenerateRandomString(4)

				firstVersionName = "latest"
				firstVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, firstVersionName)
				secondVersionName = "main"
				secondVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, secondVersionName)
				thirdVersionName = "development"
				thirdVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, thirdVersionName)
				forthVersionName = "with-pipeline-config"
				forthVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, forthVersionName)
				fmt.Println(forthVersionPacBranchName)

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
			It("a component created referencing wrong default pipeline bundle", func() {
				nonExistentPullAndPushPipeline = "docker-build-oci-min"
				wrongBuildPipelineRef = applicationApi.ComponentBuildPipeline{
					PullAndPush: &applicationApi.PipelineDefinition{
						PipelineSpecFromBundle: &applicationApi.PipelineSpecFromBundle{
							Name:   nonExistentPullAndPushPipeline,
							Bundle: "latest",
						},
					},
				}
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
								Versions: []string{firstVersionName},
							},
						},
						DefaultBuildPipeline: &wrongBuildPipelineRef,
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
			It("check component version onboarding status and failed status message", func() {
				// Wait for component test version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, firstVersionName))
				// wait for spec.containerImage to be set
				Eventually(func() bool {
					containerImage, err := f.AsKubeAdmin.CommonController.GetComponentContainerImage(componentName, testNamespace)
					Expect(err).ShouldNot(HaveOccurred())
					return containerImage != ""
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), "timed out waiting for containerImage to be set in component")
				// Check the global status message about the PR creation failure
				status, err := f.AsKubeAdmin.CommonController.GetComponentStatus(componentName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(status.Message).To(ContainSubstring("Pipeline configuration validation failed"))
				// check pac branch is not created
				doesExists, err := gitClient.BranchExists(testRepoName, firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(doesExists).To(BeFalse(), "pac branch exists, which is unexpected")
			})
			It("when global default pipeline references are fixed, PaC PR is created", func() {
				validBuildPipeline = applicationApi.ComponentBuildPipeline{
					PullAndPush: &applicationApi.PipelineDefinition{
						PipelineSpecFromBundle: &applicationApi.PipelineSpecFromBundle{
							Name:   string(constants.DockerBuildOciTAMin),
							Bundle: "latest",
						},
					},
				}
				err = f.AsKubeAdmin.CommonController.UpdateDefaultComponentBuildPipeline(componentName, testNamespace, validBuildPipeline)
				Expect(err).ShouldNot(HaveOccurred())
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
			It("another version is onboarded using wrong custom pipeline reference", func() {
				secondVersion := applicationApi.ComponentVersion{
					Name:           secondVersionName,
					Revision:       constants.SampleAppSecondRevision,
					Context:        constants.SampleAppTestContextDir,
					DockerfilePath: constants.TestDockerFilePath,
					BuildPipeline:  &wrongBuildPipelineRef,
				}
				err = f.AsKubeAdmin.CommonController.OnboardNewComponentVersion(componentName, testNamespace, secondVersion)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("check second version onboarding status and failed status message", func() {
				// Wait for component test version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, secondVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, secondVersionName))
				// Check the global status message about the PR creation failure
				Eventually(func() bool {
					status, err := f.AsKubeAdmin.CommonController.GetComponentStatus(componentName, testNamespace)
					Expect(err).ShouldNot(HaveOccurred())
					return strings.Contains(status.Message, "Pipeline configuration validation failed")
				}, 1*time.Minute, time.Second*5).Should(BeTrue(), "timeout waiting for correct component status message")
				// check pac branch is not created
				doesExists, err := gitClient.BranchExists(testRepoName, secondVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(doesExists).To(BeFalse(), "pac branch exists, which is unexpected")
			})
			It("when custom pipeline reference is fixed for second version, onboarding PaC PR is created", func() {
				err = f.AsKubeAdmin.CommonController.UpdateVersionSpecificComponentBuildPipeline(componentName, testNamespace, secondVersionName, validBuildPipeline)
				Expect(err).ShouldNot(HaveOccurred())
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == secondVersionPacBranchName {
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", secondVersionPacBranchName, testRepoName))
			})
			It("another version onboarded with custom PipelineRefGit", func() {
				thirdVersion := applicationApi.ComponentVersion{
					Name:           thirdVersionName,
					Revision:       constants.SampleAppThirdRevision,
					Context:        constants.SampleAppTestContextDir,
					DockerfilePath: constants.TestDockerFilePath,
					BuildPipeline: &applicationApi.ComponentBuildPipeline{
						PullAndPush: &applicationApi.PipelineDefinition{
							PipelineRefGit: &applicationApi.PipelineRefGit{
								Url:        testRepoUrl,
								Revision:   constants.SampleAppForthRevision,
								PathInRepo: ".tekton/pull-request.yaml",
							},
						},
					},
				}
				err = f.AsKubeAdmin.CommonController.OnboardNewComponentVersion(componentName, testNamespace, thirdVersion)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("PaC PR is created for third version", func() {
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == thirdVersionPacBranchName {
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", thirdVersionPacBranchName, testRepoName))
			})
			It("another version onboarded with custom with refering pipeline name", func() {
				forthVersion := applicationApi.ComponentVersion{
					Name:           forthVersionName,
					Revision:       constants.SampleAppForthRevision,
					Context:        constants.SampleAppTestContextDir,
					DockerfilePath: constants.TestDockerFilePath,
					BuildPipeline: &applicationApi.ComponentBuildPipeline{
						PullAndPush: &applicationApi.PipelineDefinition{
							PipelineRefName: constants.UsedDefinePipelineName,
						},
					},
				}
				err = f.AsKubeAdmin.CommonController.OnboardNewComponentVersion(componentName, testNamespace, forthVersion)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("PaC PR is created for forth version", func() {
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == forthVersionPacBranchName {
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", forthVersionPacBranchName, testRepoName))
			})
		})
	}, gitProviderEntries)
})
