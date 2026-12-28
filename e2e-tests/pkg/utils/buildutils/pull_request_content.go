package buildutils

import (
	"fmt"
	"os"
	"path/filepath"
	"text/template"

	pipelinev1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"sigs.k8s.io/yaml"
)

// Delimiters used for the test data templates. They intentionally differ from the Go
// default "{{"/"}}" so that PaC placeholders like {{revision}} survive the rendering.
const (
	templateLeftDelim  = "[["
	templateRightDelim = "]]"
)

type PullReuestYamlContent struct {
	BranchName     string
	Namespace      string
	TestRepoUrl    string
	GitOrg         string
	Context        string
	ComponentName  string
	OutputImage    string
	DockerFilePath string
}

func GetServiceAccountName(content string) (string, error) {
	var pr pipelinev1.PipelineRun
	if err := yaml.Unmarshal([]byte(content), &pr); err != nil {
		return "", err
	}
	return pr.Spec.TaskRunTemplate.ServiceAccountName, nil
}

func GetParams(content string) ([]pipelinev1.Param, error) {
	var pr pipelinev1.PipelineRun
	if err := yaml.Unmarshal([]byte(content), &pr); err != nil {
		return nil, err
	}
	return pr.Spec.Params, nil
}

func GetAnnotations(content string) (map[string]string, error) {
	var pr pipelinev1.PipelineRun
	if err := yaml.Unmarshal([]byte(content), &pr); err != nil {
		return nil, err
	}
	return pr.ObjectMeta.Annotations, nil
}

func GetLabels(content string) (map[string]string, error) {
	var pr pipelinev1.PipelineRun
	if err := yaml.Unmarshal([]byte(content), &pr); err != nil {
		return nil, err
	}
	return pr.ObjectMeta.Labels, nil
}

func GeneratePullRequestYamlContent(templateFilePath, outputFilePath, branchName, namespace, testRepoUrl, context, componentName, outputImage, dockerFilePath string) error {
	// Define the values to replace placeholders
	data := PullReuestYamlContent{
		BranchName:     branchName,
		Namespace:      namespace,
		TestRepoUrl:    testRepoUrl,
		Context:        context,
		ComponentName:  componentName,
		OutputImage:    outputImage,
		DockerFilePath: dockerFilePath,
	}

	// Parse the template file.
	// Non-standard delimiters are used because the template is a PaC pipeline definition
	// that already contains PaC placeholders in the {{placeholder}} form, which must be
	// left untouched (and would otherwise fail to parse as Go template actions).
	tmpl, err := template.New(filepath.Base(templateFilePath)).
		Delims(templateLeftDelim, templateRightDelim).
		Option("missingkey=error").
		ParseFiles(templateFilePath)
	if err != nil {
		return fmt.Errorf("error parsing template %s: %w", templateFilePath, err)
	}

	// Create the output file
	outputFile, err := os.Create(outputFilePath)
	if err != nil {
		return fmt.Errorf("error creating output file %s: %w", outputFilePath, err)
	}
	defer outputFile.Close()

	// Execute the template and write to the output file
	if err := tmpl.Execute(outputFile, data); err != nil {
		return fmt.Errorf("error executing template %s: %w", templateFilePath, err)
	}

	if err := outputFile.Close(); err != nil {
		return fmt.Errorf("error closing output file %s: %w", outputFilePath, err)
	}
	return nil
}

func GetFileContent(yamlFilePath string) (string, error) {
	data, err := os.ReadFile(yamlFilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %v", err)
	}
	return string(data), nil
}
