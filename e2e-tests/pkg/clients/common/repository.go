package common

import (
	"context"
	"fmt"

	pacv1alpha1 "github.com/openshift-pipelines/pipelines-as-code/pkg/apis/pipelinesascode/v1alpha1"
	rclient "sigs.k8s.io/controller-runtime/pkg/client"
)

func (s *SuiteController) GetRepositoryOwnedByComponent(componentName, namespace string) (*pacv1alpha1.Repository, error) {
	repositoryList := &pacv1alpha1.RepositoryList{}
	if err := s.KubeRest().List(context.Background(), repositoryList, &rclient.ListOptions{Namespace: namespace}); err != nil {
		return nil, fmt.Errorf("list PaC repositories in namespace %s: %w", namespace, err)
	}
	if len(repositoryList.Items) == 0 {
		return nil, fmt.Errorf("no PaC Repository CR found in namespace %s for component %q", namespace, componentName)
	}
	for i := range repositoryList.Items {
		repository := &repositoryList.Items[i]
		for _, ref := range repository.OwnerReferences {
			if ref.Kind == "Component" && ref.Name == componentName {
				return repository, nil
			}
		}
	}
	return nil, fmt.Errorf("no PaC Repository CR owned by component %q in namespace %s", componentName, namespace)
}
