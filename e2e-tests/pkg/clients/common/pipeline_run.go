package common

import (
	"context"
	goerrors "errors"
	"fmt"
	"time"

	applicationApi "github.com/konflux-ci/application-api/api/konflux/v1alpha1"
	"github.com/konflux-ci/build-service/e2e-tests/pkg/constants"
	"github.com/onsi/ginkgo/v2"
	g "github.com/onsi/ginkgo/v2"
	pipeline "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"knative.dev/pkg/apis"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var ErrPipelineRunNotFound = goerrors.New("no pipelinerun found")

// Method to get a component pipelinerun using label selector and target branch annotation
func (s *SuiteController) GetComponentPipelineRun(componentName, namespace, pipelineType, eventType, sha, targetBranch, contextDir string) (*pipeline.PipelineRun, error) {
	pipelineRunLabels := map[string]string{"build.konflux-ci.dev/component": componentName}
	if pipelineType != "" {
		pipelineRunLabels["pipelines.konflux-ci.dev/type"] = pipelineType
	}
	if eventType != "" {
		pipelineRunLabels["pipelinesascode.tekton.dev/event-type"] = eventType
	}
	if sha != "" {
		pipelineRunLabels["pipelinesascode.tekton.dev/sha"] = sha
	}
	list := &pipeline.PipelineRunList{}
	err := s.KubeRest().List(context.Background(), list, &client.ListOptions{LabelSelector: labels.SelectorFromSet(pipelineRunLabels), Namespace: namespace})
	if err != nil {
		return nil, fmt.Errorf("error listing pipelineruns in %s namespace: %v", namespace, err)
	}

	// filter pipelineRuns based on annotations values
	pipelineRuns := make([]pipeline.PipelineRun, 0, len(list.Items))
	for _, pr := range list.Items {
		if targetBranch != "" && pr.GetAnnotations()["build.konflux-ci.dev/target_branch"] != targetBranch {
			continue
		}
		if contextDir != "" && pr.GetAnnotations()["build.konflux-ci.dev/context"] != contextDir {
			continue
		}
		pipelineRuns = append(pipelineRuns, pr)
	}

	if len(pipelineRuns) == 1 {
		return &pipelineRuns[0], nil
	}
	if len(pipelineRuns) > 1 {
		return nil, fmt.Errorf("more than one pipelinerun (%d) found for component %s", len(pipelineRuns), componentName)
	}
	return nil, fmt.Errorf("%w for component %s", ErrPipelineRunNotFound, componentName)
}

// EnsureNoComponentPipelineRun returns nil only when the lookup definitively found no matching PipelineRun.
func (s *SuiteController) EnsureNoComponentPipelineRun(componentName, namespace, pipelineType, eventType, sha, targetBranch, contextDir string) error {
	pr, err := s.GetComponentPipelineRun(componentName, namespace, pipelineType, eventType, sha, targetBranch, contextDir)
	if err != nil {
		if goerrors.Is(err, ErrPipelineRunNotFound) {
			return nil
		}
		return fmt.Errorf("failed to check that no pipelinerun exists for component %s/%s: %w", namespace, componentName, err)
	}
	return fmt.Errorf("unexpected pipelinerun %s/%s found for component %s", pr.GetNamespace(), pr.GetName(), componentName)
}

// WaitForComponentPipelineToBeFinished waits for a given component PipelineRun to be finished
func (s *SuiteController) WaitForComponentPipelineToBeFinished(component *applicationApi.Component, pipelineType, eventType, sha, targetBranch, contextDir string) error {
	pr := &pipeline.PipelineRun{}

	const pipelineCompletionTimeout = 30 * time.Minute

	err := wait.PollUntilContextTimeout(context.Background(), constants.PipelineRunPollingInterval, pipelineCompletionTimeout, true, func(ctx context.Context) (done bool, err error) {
		pr, err = s.GetComponentPipelineRun(component.GetName(), component.GetNamespace(), pipelineType, eventType, sha, targetBranch, contextDir)

		if err != nil {
			ginkgo.GinkgoWriter.Printf("failed to get pipelinerun for the Component %s/%s\n", component.GetNamespace(), component.GetName())
			return false, nil
		}

		succeededCondition := pr.GetStatusCondition().GetCondition(apis.ConditionSucceeded)
		ginkgo.GinkgoWriter.Printf("PipelineRun %s reason: %s\n", pr.Name, succeededCondition.GetReason())

		if !pr.IsDone() {
			return false, nil
		}

		if succeededCondition.IsTrue() {
			return true, nil
		}

		// The pipelinerun reached a terminal state other than success, no point in waiting any longer.
		return false, fmt.Errorf("pipelinerun %s/%s finished unsuccessfully, reason: %s, message: %s",
			pr.GetNamespace(), pr.GetName(), succeededCondition.GetReason(), succeededCondition.GetMessage())
	})
	if err != nil {
		return err
	}
	return nil
}

// ListAllPipelineRuns returns a list of all pipelineRuns in a namespace.
func (s *SuiteController) ListAllPipelineRuns(ns string) (*pipeline.PipelineRunList, error) {
	pipelineRunList := &pipeline.PipelineRunList{}
	if err := s.KubeRest().List(context.Background(), pipelineRunList, &client.ListOptions{Namespace: ns}); err != nil {
		return nil, fmt.Errorf("failed to list pipelineruns in namespace %s: %w", ns, err)
	}
	return pipelineRunList, nil
}

// DeletePipelineRunIgnoreFinalizers deletes PipelineRuns (removing the finalizers field, first)
func (s *SuiteController) DeletePipelineRunIgnoreFinalizers(ns, name string) error {
	err := wait.PollUntilContextTimeout(context.Background(), time.Second, 30*time.Second, true, func(ctx context.Context) (done bool, err error) {
		pipelineRunCR := pipeline.PipelineRun{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
			},
		}
		patch := client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`))
		if err := s.KubeRest().Patch(context.Background(), &pipelineRunCR, patch); err != nil {
			if errors.IsNotFound(err) {
				// PipelineRun CR is already removed
				return true, nil
			}
			g.GinkgoWriter.Printf("unable to patch PipelineRun '%s' in '%s': %v\n", pipelineRunCR.Name, pipelineRunCR.Namespace, err)
			return false, nil

		}
		if err := s.KubeRest().Delete(context.Background(), &pipelineRunCR); err != nil {
			if errors.IsNotFound(err) {
				return true, nil
			}
			g.GinkgoWriter.Printf("unable to delete PipelineRun '%s' in '%s': %v\n", pipelineRunCR.Name, pipelineRunCR.Namespace, err)
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("deletion of PipelineRun '%s' in '%s' timed out", name, ns)
	}
	return nil
}

// DeleteAllPipelineRunsInASpecificNamespace deletes all PipelineRuns in a given namespace (removing the finalizers field, first)
func (s *SuiteController) DeleteAllPipelineRunsInASpecificNamespace(ns string) error {
	pipelineRunList, err := s.ListAllPipelineRuns(ns)
	if err != nil || pipelineRunList == nil {
		return fmt.Errorf("unable to list all PipelineRuns in '%s': %v", ns, err)
	}
	for _, pipelineRun := range pipelineRunList.Items {
		err := s.DeletePipelineRunIgnoreFinalizers(ns, pipelineRun.Name)
		if err != nil {
			return err
		}
	}
	return nil
}
