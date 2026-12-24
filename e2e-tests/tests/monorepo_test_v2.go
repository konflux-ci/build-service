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
	DescribeTableSubtree("test git provider", Label("monorepo"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("component onboarding", Ordered, func() {
			var testNamespace, componentName, imageRepositoryName string
			var testRepoName, testRepoUrl, createdFileSHA string
			var firstVersionName, secondVersionName, firstVersionPacBranchName, secondVersionPacBranchName string
			var plr *pipeline.PipelineRun
			var prNumber int
			var gitProviderAnnotation map[string]string

			BeforeAll(func() {
				f, err = framework.NewFramework(utils.GetGeneratedNamespace(constants.BuildServiceE2ETestNamespacePrefix))
				Expect(err).NotTo(HaveOccurred())
				gitClient, testRepoName, testRepoUrl = SetupGitProviderWithConfigV2(f, gitProvider, constants.SampleAppTestRepoName)

				testNamespace = f.TestNamespace
				componentName = fmt.Sprintf("%s-%s", "test-comp", util.GenerateRandomString(6))
				imageRepositoryName = "image-repository-" + util.GenerateRandomString(4)

				firstVersionName = "monorepo-v1"
				firstVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, firstVersionName)
				secondVersionName = "monorepo-v2"
				secondVersionPacBranchName = fmt.Sprintf("%s-%s-%s", constants.PaCPullRequestBranchPrefix, componentName, secondVersionName)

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
			It("component created with two versions from same git branch successfully", func() {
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
									Revision:       constants.MonoRepoRivision,
									Context:        constants.SampleAppTestContextDir,
									DockerfilePath: constants.TestDockerFilePath,
								},
								{
									Name:           secondVersionName,
									Revision:       constants.MonoRepoRivision,
									Context:        constants.MonoRepoContextDir,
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
			It("check component all version onboarding status", func() {
				// Wait for component first version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, firstVersionName))
				// Wait for component second version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, secondVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, secondVersionName))
			})
			It("should lead to a PaC onboarding PR creation for first version", func() {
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
			It("triggers a PipelineRun for first version", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", "", constants.MonoRepoRivision, constants.SampleAppTestContextDir)
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for version %s with error: %v\n", firstVersionName, err)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*10, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, componentName))
			})
			It("should lead to PaC onboarding PR creation for second version", func() {
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == secondVersionPacBranchName {
							prNumber = pr.Number
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", secondVersionPacBranchName, testRepoName))
			})
			It("triggers a PipelineRun for second version", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", "", constants.MonoRepoRivision, constants.MonoRepoContextDir)
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for version %s with error: %v\n", secondVersionName, err)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*5, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, componentName))
			})
			It("add a new commit to the first version onboarding PR", func() {
				// remove all the existing pipelineruns in the test namespace
				err := f.AsKubeAdmin.CommonController.DeleteAllPipelineRunsInASpecificNamespace(testNamespace)
				Expect(err).ShouldNot(HaveOccurred())
				// add a commit to the first version onboading PR
				fileToCreatePath := fmt.Sprintf(".tekton/%s-readme.md", componentName)
				createdFile, err := gitClient.CreateFile(testRepoName, fileToCreatePath, fmt.Sprintf("test PaC branch %s update", firstVersionPacBranchName), firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				createdFileSHA = createdFile.CommitSHA
				GinkgoWriter.Println("created file sha:", createdFileSHA)
			})
			It("verify that new build pipeline is created for first version only, and not for the second version", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", createdFileSHA, constants.MonoRepoRivision, constants.SampleAppTestContextDir)
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for version %s with error: %v\n", firstVersionName, err)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*10, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, componentName))

				GinkgoWriter.Printf("waiting for one minute and expecting that no pipelinerun is triggered for second version")
				Consistently(func() bool {
					componentPipelineRun, _ := f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", createdFileSHA, constants.MonoRepoRivision, constants.MonoRepoContextDir)
					if componentPipelineRun != nil {
						GinkgoWriter.Printf("While waiting for no pipeline to be triggered, found Pipelinerun: %s\n", componentPipelineRun.GetName())
					}
					return componentPipelineRun == nil
				}, 1*time.Minute, constants.PipelineRunPollingInterval).Should(BeTrue(), fmt.Sprintf("expected no PipelineRun to be triggered for the component %s in %s namespace", componentName, testNamespace))
			})
			It("second version onboarding PR is merged", func() {
				Eventually(func() error {
					_, err = gitClient.MergePullRequest(testRepoName, prNumber)
					return err
				}, time.Minute).ShouldNot(HaveOccurred(), fmt.Sprintf("error when merging PaC pull request #%d in repo %s", prNumber, testRepoName))
			})
			It("offboard first version from component", func() {
				err = f.AsKubeAdmin.CommonController.RemoveComponentVersion(componentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to remove version %q in component", firstVersionName))
				// Waiting for 1 minute to see if the version is removed from the component status
				Eventually(func() bool {
					notExists, err := f.AsKubeAdmin.CommonController.ComponentVersionShouldNotExistsInStatus(componentName, testNamespace, firstVersionName)
					Expect(err).ShouldNot(HaveOccurred(), "failed to check if version still exists in component status")
					return notExists == true
				}, time.Minute*1, time.Second*5).Should(BeTrue(), "removed version still exists in the component status")
				// pacBranch is removed for the first version
				doesExists, err := gitClient.BranchExists(testRepoName, firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(doesExists).To(BeFalse(), "pac branch still exists in git")
			})
			It("make a change in first version context dir, it should not trigger pipelinerun", func() {
				// remove all the existing pipelineruns in the test namespace
				err := f.AsKubeAdmin.CommonController.DeleteAllPipelineRunsInASpecificNamespace(testNamespace)
				Expect(err).ShouldNot(HaveOccurred())
				// Create a temp Branch First
				tempBranchName := "temp"
				err = gitClient.CreateBranch(testRepoName, constants.MonoRepoRivision, "", tempBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				// add a file change inside first version context dir
				fileToCreatePath := fmt.Sprintf("%s/%s-readme.md", constants.SampleAppTestContextDir, componentName)
				_, err = gitClient.CreateFile(testRepoName, fileToCreatePath, fmt.Sprintf("test change for %s", firstVersionName), tempBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				// Create the pull request
				_, err = gitClient.CreatePullRequest(testRepoName, "Test Change PR", "testing changes", tempBranchName, constants.MonoRepoRivision)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("check that there is no pipelinerun created", func() {
				GinkgoWriter.Printf("waiting for one minute and expecting that no pipelinerun is triggered for second version")
				Consistently(func() bool {
					componentPipelineRun, _ := f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", "", constants.MonoRepoRivision, constants.MonoRepoContextDir)
					if componentPipelineRun != nil {
						GinkgoWriter.Printf("While waiting for no pipeline to be triggered, found Pipelinerun: %s\n", componentPipelineRun.GetName())
					}
					return componentPipelineRun == nil
				}, 1*time.Minute, constants.PipelineRunPollingInterval).Should(BeTrue(), fmt.Sprintf("expected no PipelineRun to be triggered for the version %s in %s namespace", secondVersionName, testNamespace))
			})
		})
	}, gitProviderEntries)
})
