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
	DescribeTableSubtree("test git provider", Label("component-onboarding"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("component onboarding", Ordered, func() {
			var testNamespace, componentName, imageRepositoryName, imageRepoUrl string
			var testRepoName, testRepoUrl, createdFileSHA, mergeResultSha string
			var firstVersionName, secondVersionName, thirdVersionName, firstVersionPacBranchName, secondVersionPacBranchName, thirdVersionPacBranchName string
			var prNumber int
			var component *applicationApi.Component
			var plr *pipeline.PipelineRun
			var gitProviderAnnotation map[string]string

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
			It("component created successfully", func() {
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
				component, err = f.AsKubeAdmin.CommonController.CreateComponent(componentObject)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create component: %s", componentName))
			})
			It("image repository is created successfully", func() {
				_, err = f.AsKubeAdmin.CommonController.CreateImageRepositoryCR(imageRepositoryName, testNamespace, "public", "", componentName, true, false)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to create image repository cr: %q", imageRepositoryName))

				// Wait for image repository to be ready
				err = f.AsKubeAdmin.CommonController.WaitForImageRepositoryToBeReady(imageRepositoryName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while waiting for image repository %q to be ready", imageRepositoryName))

				// Get ImageURL from IR
				imageRepoUrl, err = f.AsKubeAdmin.CommonController.GetImageURLFromIR(imageRepositoryName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("check component version onboarding status", func() {
				// Wait for component test version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, firstVersionName))
			})
			It("should lead to a PaC onboarding PR creation", func() {
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == firstVersionPacBranchName {
							prNumber = pr.Number
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", firstVersionPacBranchName, testRepoName))
			})
			It("check pull-rquest.yaml content is correct", func() {
				// Read the pull-request.yaml file content
				pullRequestYamlFile, err := gitClient.GetFile(testRepoName, fmt.Sprintf("%s/%s-%s-%s", ".tekton", componentName, firstVersionName, "pull-request.yaml"), firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				// Check Service Account Name is correct
				saName, err := buildutils.GetServiceAccountName(pullRequestYamlFile.Content)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(saName).To(Equal("build-pipeline-"+componentName), "service account name is not correct")
				// Check the pipelinerun params has correct values
				pipelinerunParams, err := buildutils.GetParams(pullRequestYamlFile.Content)
				Expect(err).ShouldNot(HaveOccurred())
				for _, param := range pipelinerunParams {
					if param.Name == "dockerfile" {
						Expect(param.Value.StringVal).To(Equal(constants.TestDockerFilePath), "dockerfile param value is not correct")
					}
					if param.Name == "path-context" {
						Expect(param.Value.StringVal).To(Equal(constants.SampleAppTestContextDir), "path-context param value is not correct")
					}
					if param.Name == "output-image" {
						Expect(param.Value.StringVal).To(Equal(imageRepoUrl+":on-pr-{{revision}}"), "dockerfile param value is not correct")
					}
				}
				// Check the pipelinerun annotations has correct values
				annotations, err := buildutils.GetAnnotations(pullRequestYamlFile.Content)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(annotations["pipelinesascode.tekton.dev/on-cel-expression"]).To(ContainSubstring("event == \"pull_request\" && target_branch == \""+constants.SampleAppTestRivision+"\" && builds_enabled == \"true\" && ( \"go-app/***\".pathChanged() || \".tekton/"+componentName+"-"+firstVersionName+"-pull-request.yaml\".pathChanged() )"), "cel-expression in not correct")
				Expect(annotations["build.konflux-ci.dev/context"]).To(Equal(constants.SampleAppTestContextDir), "context in annotations is not correct")
				// Check labels are correct
				labels, err := buildutils.GetLabels(pullRequestYamlFile.Content)
				Expect(labels["build.konflux-ci.dev/version"]).To(Equal(firstVersionName), "version value in labels is not correct")
			})
			It("check push.yaml content is correct", func() {
				// Read the push.yaml file content
				pushYamlFile, err := gitClient.GetFile(testRepoName, fmt.Sprintf("%s/%s-%s-%s", ".tekton", componentName, firstVersionName, "push.yaml"), firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				// Check Service Account Name is correct
				saName, err := buildutils.GetServiceAccountName(pushYamlFile.Content)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(saName).To(Equal("build-pipeline-"+componentName), "service account name is not correct")
				// Check the pipelineRun params has correct values
				pipelinerunParams, err := buildutils.GetParams(pushYamlFile.Content)
				Expect(err).ShouldNot(HaveOccurred())
				for _, param := range pipelinerunParams {
					if param.Name == "dockerfile" {
						Expect(param.Value.StringVal).To(Equal(constants.TestDockerFilePath), "dockerfile param value is not correct")
					}
					if param.Name == "path-context" {
						Expect(param.Value.StringVal).To(Equal(constants.SampleAppTestContextDir), "path-context param value is not correct")
					}
					if param.Name == "output-image" {
						Expect(param.Value.StringVal).To(Equal(imageRepoUrl+":{{revision}}"), "dockerfile param value is not correct")
					}
				}
				// Check the pipelinerun annotations has correct values
				annotations, err := buildutils.GetAnnotations(pushYamlFile.Content)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(annotations["pipelinesascode.tekton.dev/on-cel-expression"]).To(ContainSubstring("event == \"push\" && target_branch == \""+constants.SampleAppTestRivision+"\" && builds_enabled == \"true\" && ( \"go-app/***\".pathChanged() || \".tekton/"+componentName+"-"+firstVersionName+"-push.yaml\".pathChanged() )"), "cel-expression in not correct")
				Expect(annotations["build.konflux-ci.dev/context"]).To(Equal(constants.SampleAppTestContextDir), "context in annotations is not correct")
				// Check labels are correct
				labels, err := buildutils.GetLabels(pushYamlFile.Content)
				Expect(labels["build.konflux-ci.dev/version"]).To(Equal(firstVersionName), "version value in labels is not correct")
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
			It("the PipelineRun should eventually finish successfully", func() {
				Expect(f.AsKubeAdmin.CommonController.WaitForComponentPipelineToBeFinished(component, "build", "", "", constants.SampleAppTestRivision, "")).To(Succeed())
			})
			It("add a new commit to the onboarding PR", func() {
				fileToCreatePath := fmt.Sprintf(".tekton/%s-readme.md", componentName)
				createdFile, err := gitClient.CreateFile(testRepoName, fileToCreatePath, fmt.Sprintf("test PaC branch %s update", firstVersionPacBranchName), firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				createdFileSHA = createdFile.CommitSHA
				GinkgoWriter.Println("created file sha:", createdFileSHA)
			})
			It("triggering another PipelineRun", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", createdFileSHA, constants.SampleAppTestRivision, "")
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been retriggered yet for the component %s/%s\n", testNamespace, componentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*5, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to retrigger for the component %s/%s", testNamespace, componentName))
			})
			It("new pipelineRun should eventually finish successfully", func() {
				Expect(f.AsKubeAdmin.CommonController.WaitForComponentPipelineToBeFinished(component, "build", "", createdFileSHA, constants.SampleAppTestRivision, "")).To(Succeed())
			})
			It("onboarding PR is merged, it successfully triggers push pipelinerun", func() {
				var mergeResult *git.PullRequest
				Eventually(func() error {
					mergeResult, err = gitClient.MergePullRequest(testRepoName, prNumber)
					return err
				}, time.Minute).ShouldNot(HaveOccurred(), fmt.Sprintf("error when merging PaC pull request #%d in repo %s", prNumber, testRepoName))

				mergeResultSha = mergeResult.MergeCommitSHA
				GinkgoWriter.Println("merged result sha:", mergeResultSha)
			})
			It("eventually leads to triggering push PipelineRun", func() {
				Eventually(func() error {
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "push", mergeResultSha, constants.SampleAppTestRivision, "")
					if err != nil {
						GinkgoWriter.Printf("Push pipelineRun has not been created yet for the component %s/%s\n", testNamespace, componentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("push pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*10, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the push pipelineRun to start for the component %s/%s", testNamespace, componentName))
			})
			It("push pipelineRun should eventually finish", func() {
				Expect(f.AsKubeAdmin.CommonController.WaitForComponentPipelineToBeFinished(component, "build", "push", mergeResultSha, constants.SampleAppTestRivision, "")).To(Succeed())
			})
			It("add another version to the component group", func() {
				secondVersion := applicationApi.ComponentVersion{
					Name:           secondVersionName,
					Revision:       constants.SampleAppSecondRevision,
					Context:        constants.SampleAppTestContextDir,
					DockerfilePath: constants.TestDockerFilePath,
				}
				err = f.AsKubeAdmin.CommonController.OnboardNewComponentVersion(componentName, testNamespace, secondVersion)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("check new version onboarding status", func() {
				// Wait for component version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, secondVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, secondVersionName))
			})
			It("should lead to another PaC onboarding PR creation", func() {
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
					plr, err = f.AsKubeAdmin.CommonController.GetComponentPipelineRun(componentName, testNamespace, "build", "", "", constants.SampleAppSecondRevision, "")
					if err != nil {
						GinkgoWriter.Printf("PipelineRun has not been created yet for the component %s/%s\n", testNamespace, componentName)
						return err
					}
					if !plr.HasStarted() {
						return fmt.Errorf("pipelinerun %s/%s hasn't started yet", plr.GetNamespace(), plr.GetName())
					}
					return nil
				}, time.Minute*5, constants.PipelineRunPollingInterval).Should(Succeed(), fmt.Sprintf("timed out when waiting for the PipelineRun to start for the component %s/%s", testNamespace, componentName))
			})
			It("update version list to remove a version and add a version", func() {
				thirdVersion := applicationApi.ComponentVersion{
					Name:           thirdVersionName,
					Revision:       constants.SampleAppThirdRevision,
					Context:        constants.SampleAppTestContextDir,
					DockerfilePath: constants.TestDockerFilePath,
				}
				err = f.AsKubeAdmin.CommonController.UpdateVersionList(componentName, testNamespace, thirdVersion, secondVersionName)
				Expect(err).ShouldNot(HaveOccurred())
			})
			It("check version update status", func() {
				// Wait for component new version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, thirdVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, thirdVersionName))
				// Waiting for 1 minute to see if version is removed from the component status
				Eventually(func() bool {
					notExists, err := f.AsKubeAdmin.CommonController.ComponentVersionShouldNotExistsInStatus(componentName, testNamespace, secondVersionName)
					Expect(err).ShouldNot(HaveOccurred(), "failed to check if version still exists in component status")
					return notExists == true
				}, time.Minute*1, time.Second*5).Should(BeTrue(), "removed version still exists in the component status")
			})
			It("check related resources are created and removed", func() {
				Eventually(func() bool {
					prs, err := git.ListPullRequestsWithRetry(gitClient, testRepoName)
					Expect(err).ShouldNot(HaveOccurred())
					for _, pr := range prs {
						if pr.SourceBranch == thirdVersionPacBranchName {
							prNumber = pr.Number
							return true
						}
					}
					return false
				}, 5*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out when waiting for init PaC PR (branch name '%s') to be created in %s repository", thirdVersionPacBranchName, testRepoName))
				// pacBranch is removed for the removed version
				doesExists, err := gitClient.BranchExists(testRepoName, secondVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(doesExists).To(BeFalse(), "pac branch still exists in git")
			})
			It("set skip-offboarding-pr to true and remove a version", func() {
				err = f.AsKubeAdmin.CommonController.SetSkipOffBoardingPR(componentName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), "failed to set skip-offboarding-pr in component")
				// Remove first version from component
				err = f.AsKubeAdmin.CommonController.RemoveComponentVersion(componentName, testNamespace, thirdVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to remove version %q in component", thirdVersionName))
			})
			It("check component status is correct and the pac branch still exists", func() {
				// Waiting for 1 minute to see if the version is removed from the component status
				Eventually(func() bool {
					notExists, err := f.AsKubeAdmin.CommonController.ComponentVersionShouldNotExistsInStatus(componentName, testNamespace, thirdVersionName)
					Expect(err).ShouldNot(HaveOccurred(), "failed to check if version still exists in component status")
					return notExists == true
				}, time.Minute*1, time.Second*5).Should(BeTrue(), "removed version still exists in the component status")
				// pacBranch should exists for the removed version
				doesExists, err := gitClient.BranchExists(testRepoName, thirdVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(doesExists).To(BeTrue(), "pac branch is removed, which is unexpected")
			})
		})
	}, gitProviderEntries)
})
