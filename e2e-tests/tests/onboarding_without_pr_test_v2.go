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
	DescribeTableSubtree("test component onboarding", Label("without-pr"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("without PR", Ordered, func() {
			var testNamespace, componentName, imageRepositoryName string
			var testRepoName, testRepoUrl string
			var imageRepoUrl string
			var firstVersionName, firstVersionPacBranchName string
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

				// Get ImageURL from IR
				imageRepoUrl, err = f.AsKubeAdmin.CommonController.GetImageURLFromIR(imageRepositoryName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred())

			})
			It("check component version onboarding status", func() {
				// Wait for component test version status to succeed
				err = f.AsKubeAdmin.CommonController.WaitForComponentVersionOnboardingToSucceed(componentName, testNamespace, firstVersionName)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed while checking component %q version %q status to succeeded", componentName, firstVersionName))
			})
			It("check related resources are created successfully", func() {
				// check SA named build-pipeline-<component-name> is created
				saName := "build-pipeline-" + componentName
				doesExists, err := f.AsKubeAdmin.CommonController.ServiceAccountExists(saName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to check if service account %q exists", saName))
				Expect(doesExists).To(BeTrue(), "service account does not exists, which is unexpected")

				// check repository object is created
				_, err = f.AsKubeAdmin.CommonController.GetRepositoryOwnedByComponent(componentName, testNamespace)
				Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to get repository for component %q", componentName))
			})
			It("create a PR manually", func() {
				templateYamlFilePath := "../data/pull-request-template.yaml"
				outputFilePath := fmt.Sprintf("%s%s%s", "../data/pull-request-", util.GenerateRandomString(4), ".yaml")
				// Create PaC Branch First
				err = gitClient.CreateBranch(testRepoName, constants.SampleAppTestRivision, "", firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				// Commit the pull-request.yaml to the PaC branch
				err = buildutils.GeneratePullRequestYamlContent(templateYamlFilePath, outputFilePath, constants.SampleAppTestRivision, testNamespace, testRepoUrl, constants.SampleAppTestContextDir, componentName, imageRepoUrl, constants.TestDockerFilePath)
				Expect(err).ShouldNot(HaveOccurred())
				prFilePath := ".tekton/pull-request.yaml"
				prFileContent, err := buildutils.GetFileContent(outputFilePath)
				Expect(err).ShouldNot(HaveOccurred())
				_, err = gitClient.CreateFile(testRepoName, prFilePath, prFileContent, firstVersionPacBranchName)
				Expect(err).ShouldNot(HaveOccurred())
				// Create the pull request
				_, err = gitClient.CreatePullRequest(testRepoName, "onboarding PR", "creating onboarding PR", firstVersionPacBranchName, constants.SampleAppTestRivision)
				Expect(err).ShouldNot(HaveOccurred())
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
		})
	}, gitProviderEntries)
})
