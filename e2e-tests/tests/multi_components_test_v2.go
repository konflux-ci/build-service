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
	DescribeTableSubtree("test git provider", Label("samerepo"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("component onboarding", Ordered, func() {
			var testNamespace, firstComponentName, secondComponentName, firstImageRepositoryName, secondImageRepositoryName string
			var testRepoName, testRepoUrl, createdFileSHA string
			var firstVersionName, secondVersionName, firstVersionPacBranchName, secondVersionPacBranchName string
			var plr *pipeline.PipelineRun
			var gitProviderAnnotation map[string]string

			BeforeAll(func() {
				f, err = framework.NewFramework(utils.GetGeneratedNamespace(constants.BuildServiceE2ETestNamespacePrefix))
				Expect(err).NotTo(HaveOccurred())
				gitClient, testRepoName, testRepoUrl = SetupGitProviderWithConfigV2(f, gitProvider, constants.SampleAppTestRepoName)

				testNamespace = f.TestNamespace
				firstComponentName = fmt.Sprintf("%s-%s", "test-comp", util.GenerateRandomString(6))
				secondComponentName = fmt.Sprintf("%s-%s", "test-comp", util.GenerateRandomString(6))
				firstImageRepositoryName = "image-repository-" + util.GenerateRandomString(4)
				secondImageRepositoryName = "image-repository-" + util.GenerateRandomString(4)

				firstVersionName = "latest"
				firstVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, firstComponentName, firstVersionName)
				secondVersionName = "main"
				secondVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, secondComponentName, secondVersionName)

				if gitProvider == git.ForgejoProvider {
					gitProviderAnnotation = map[string]string{"git-provider": "forgejo"}
				}

			})
			AfterAll(func() {
				if !CurrentSpecReport().Failed() {
					Expect(f.AsKubeAdmin.CommonController.DeleteComponent(firstComponentName, testNamespace)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete component %s", firstComponentName))
					Expect(f.AsKubeAdmin.CommonController.DeleteComponent(secondComponentName, testNamespace)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete component %s", secondComponentName))
					Expect(f.AsKubeAdmin.CommonController.DeleteImageRepositoryCR(firstImageRepositoryName, testNamespace)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete imagerepository %s", firstImageRepositoryName))
					Expect(f.AsKubeAdmin.CommonController.DeleteImageRepositoryCR(secondImageRepositoryName, testNamespace)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete imagerepository %s", secondImageRepositoryName))
					Expect(gitClient.DeleteRepositoryIfExists(testRepoName)).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete repository: %s", testRepoName))
				}
			})
			It("create two components pointing to the same git repo", func() {
				// Create the first component
				componentObject1 := &applicationApi.Component{
					ObjectMeta: metav1.ObjectMeta{
						Name:        firstComponentName,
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
				_, err = f.AsKubeAdmin.CommonController.CreateComponent(componentObject1)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create component: %s", firstComponentName))
				// Create the first component
				componentObject2 := &applicationApi.Component{
					ObjectMeta: metav1.ObjectMeta{
						Name:        secondComponentName,
						Namespace:   testNamespace,
						Annotations: gitProviderAnnotation,
					},
					Spec: applicationApi.ComponentSpec{
						Source: applicationApi.ComponentSource{
							GitURL: testRepoUrl,
							Versions: []applicationApi.ComponentVersion{
								{
									Name:           secondVersionName,
									Revision:       constants.SampleAppSecondRevision,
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
				_, err = f.AsKubeAdmin.CommonController.CreateComponent(componentObject2)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create component: %s", secondComponentName))
			})
			It("image repository for both is created successfully", func() {
				_, err = f.AsKubeAdmin.CommonController.CreateImageRepositoryCR(firstImageRepositoryName, testNamespace, "public", "", firstComponentName, true, false)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create image repository cr: %q", firstImageRepositoryName))
				_, err = f.AsKubeAdmin.CommonController.CreateImageRepositoryCR(secondImageRepositoryName, testNamespace, "public", "", secondComponentName, true, false)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create image repository cr: %q", secondImageRepositoryName))

				// Wait for image repositories to be ready
				err = f.AsKubeAdmin.CommonController.WaitForImageRepositoryToBeReady(firstImageRepositoryName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while waiting for image repository %q to be ready", firstImageRepositoryName))
				err = f.AsKubeAdmin.CommonController.WaitForImageRepositoryToBeReady(secondImageRepositoryName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while waiting for image repository %q to be ready", secondImageRepositoryName))
			})
			It("check components version onboarding status", func() {
				// Wait for component first version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(firstComponentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", firstComponentName, firstVersionName))
				// Wait for component second version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(secondComponentName, testNamespace, secondVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", secondComponentName, secondVersionName))
			})
			It("should lead to a PaC onboarding PR creation for first component", func() {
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
			It("triggers a PipelineRun for first component", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(firstComponentName, testNamespace, "build", "", "", constants.SampleAppTestRivision, "")
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for the component %s/%s\n", testNamespace, firstComponentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*10, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, firstComponentName))
			})
			It("should lead to PaC onboarding PR creation for second component", func() {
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
			It("triggers a PipelineRun for second component", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(secondComponentName, testNamespace, "build", "", "", constants.SampleAppSecondRevision, "")
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for the component %s/%s\n", testNamespace, secondComponentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*5, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, secondComponentName))
			})
			It("remove first component, check offboarding is successfull", func() {
				err = f.AsKubeAdmin.CommonController.DeleteComponent(firstComponentName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to delete component: %q", firstComponentName))
				Eventually(func() bool {
					doesExists, err := gitClient.BranchExists(testRepoName, firstVersionPacBranchName)
					Expect(err).ShouldNot(HaveOccurred(), "failed while checking if pac branch exists for first component")
					return doesExists
				}, time.Minute*1, time.Second*5).Should(BeFalse(), "first component pac branch still exists")
			})
			It("add a commit to the second component onboarding PR, it should trigger the pipelinerun", func() {
				// remove all the existing pipelineruns in the test namespace
				err := f.AsKubeAdmin.CommonController.DeleteAllPipelineRunsInASpecificNamespace(testNamespace)
				Expect(err).ShouldNot(HaveOccurred())
				// Add a new commit to the second component onboarding PR
				fileToCreatePath := fmt.Sprintf(".tekton/%s-readme.md", secondComponentName)
				createdFile, err := gitClient.CreateFile(testRepoName, fileToCreatePath, fmt.Sprintf("test PaC branch %s update", secondVersionPacBranchName), secondVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				createdFileSHA = createdFile.CommitSHA
				GinkgoWriter.Println("created file sha:", createdFileSHA)
			})
			It("verify that new build pipeline is triggered for second component", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(secondComponentName, testNamespace, "build", "", createdFileSHA, constants.SampleAppSecondRevision, "")
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been retriggered yet for the component %s\n", secondComponentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*5, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to retrigger for the component %s", secondComponentName))
			})
		})
	}, gitProviderEntries)
})
