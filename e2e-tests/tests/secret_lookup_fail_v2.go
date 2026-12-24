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
	"github.com/konflux-ci/build-service/e2e-tests/pkg/utils/buildutils"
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
	DescribeTableSubtree("test git provider", Label("secret-lookup-fail"), func(gitProvider git.GitProvider, gitPrefix string) {
		// separate Describe is needed to avoid skipping tests for other git providers when one fails
		Describe("secret lookup fails", Ordered, func() {
			var testNamespace, componentName, imageRepositoryName string
			var testRepoName, testRepoUrl, pacSecretName string
			var firstVersionName string
			var gitProviderAnnotation map[string]string

			BeforeAll(func() {
				f, err = framework.NewFramework(utils.GetGeneratedNamespace(constants.BuildServiceE2ETestNamespacePrefix))
				Expect(err).NotTo(HaveOccurred())

				// Setup gitClient, do initialization and create build secret
				gitClient, err = f.AsKubeAdmin.CommonController.GitClients.Get(gitProvider)
				Expect(err).NotTo(HaveOccurred())

				pacSecretName = fmt.Sprintf("%s-pac-secret", gitPrefix)
				wrongSecretRepoAnnotation := "some-dummy-repo"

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
					secretAnnotations := map[string]string{"appstudio.redhat.com/scm.repository": fmt.Sprintf("%s/%s", noAppOrgName, wrongSecretRepoAnnotation)}
					err = buildutils.CreateBuildSecret(f, pacSecretName, secretAnnotations, githubToken, "github.com")
					Expect(err).ShouldNot(HaveOccurred(), "failed to create org wide build secret")
				case git.GitLabProvider:
					gitlabToken := utils.GetEnv(constants.GITLAB_BOT_TOKEN_ENV, "")
					clonedRepoName := fmt.Sprintf("%s-%s", constants.SampleAppTestRepoName, util.GenerateRandomString(4))
					testRepoName = fmt.Sprintf("%s/%s", gitlabOrg, clonedRepoName)
					err = gitClient.ForkRepository(fmt.Sprintf("%s/%s", gitlabOrg, constants.SampleAppTestRepoName), testRepoName)
					Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to fork repository: %s", testRepoName))
					testRepoUrl = fmt.Sprintf(gitlabUrlFormat, testRepoName)
					secretAnnotations := map[string]string{"appstudio.redhat.com/scm.repository": fmt.Sprintf("%s/%s", gitlabOrg, wrongSecretRepoAnnotation)}
					err = buildutils.CreateBuildSecret(f, pacSecretName, secretAnnotations, gitlabToken, "gitlab.com")
					Expect(err).ShouldNot(HaveOccurred(), "failed to create org wide build secret")
				case git.ForgejoProvider:
					forgejoToken := utils.GetEnv(constants.CODEBERG_BOT_TOKEN_ENV, "")
					clonedRepoName := fmt.Sprintf("%s-%s", constants.SampleAppTestRepoName, util.GenerateRandomString(4))
					testRepoName = fmt.Sprintf("%s/%s", forgejoOrg, clonedRepoName)
					err = gitClient.ForkRepository(fmt.Sprintf("%s/%s", forgejoOrg, constants.SampleAppTestRepoName), testRepoName)
					Expect(err).ShouldNot(HaveOccurred(), fmt.Sprintf("failed to fork repository: %s", testRepoName))
					testRepoUrl = fmt.Sprintf(forgejoUrlFormat, testRepoName)
					secretAnnotations := map[string]string{"appstudio.redhat.com/scm.repository": fmt.Sprintf("%s/%s", forgejoOrg, wrongSecretRepoAnnotation)}
					err = buildutils.CreateBuildSecret(f, pacSecretName, secretAnnotations, forgejoToken, "codeberg.org")
					Expect(err).ShouldNot(HaveOccurred(), "failed to create org wide build secret")
				default:
					Fail("Unknown Git Provider")
				}

				testNamespace = f.TestNamespace
				componentName = fmt.Sprintf("%s-%s", "test-comp", util.GenerateRandomString(6))
				imageRepositoryName = "image-repository-" + util.GenerateRandomString(4)
				firstVersionName = "latest"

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
			It("check component status has correct failure message", func() {
				var failureMessageToCheck string
				Eventually(func() bool {
					componentStatus, err := f.AsKubeAdmin.CommonController.GetComponentStatus(componentName, testNamespace)
					Expect(err).ShouldNot(HaveOccurred())
					if gitProvider == git.GitHubProvider {
						failureMessageToCheck = "Failed to get git client"
					} else {
						failureMessageToCheck = "Failed to get webhook data and PaC secret"
					}
					return strings.Contains(componentStatus.Message, failureMessageToCheck)
				}, 2*time.Minute, time.Second*5).Should(BeTrue(), fmt.Sprintf("timed out waiting for failure message for component: %q", componentName))
			})
		})
	}, gitProviderEntries)
})
