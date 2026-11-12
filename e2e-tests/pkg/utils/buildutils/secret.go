package buildutils

import (
	"fmt"

	"github.com/konflux-ci/build-service/e2e-tests/pkg/framework"
	v1 "k8s.io/api/core/v1"
)

// CreateGitlabBuildSecret creates a Kubernetes secret for GitLab build credentials
func CreateBuildSecret(f *framework.Framework, secretName string, annotations map[string]string, token, host string) error {
	buildSecret := v1.Secret{}
	buildSecret.Name = secretName
	buildSecret.Labels = map[string]string{
		"appstudio.redhat.com/credentials": "scm",
		"appstudio.redhat.com/scm.host":    host,
	}
	if annotations != nil {
		buildSecret.Annotations = annotations
	}
	buildSecret.Type = "kubernetes.io/basic-auth"
	buildSecret.StringData = map[string]string{
		"password": token,
	}
	_, err := f.AsKubeAdmin.CommonController.CreateSecret(f.TestNamespace, &buildSecret)
	if err != nil {
		return fmt.Errorf("error creating build secret: %v", err)
	}
	return nil
}
