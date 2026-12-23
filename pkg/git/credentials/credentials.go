package credentials

import (
	"context"

	"github.com/konflux-ci/build-service/pkg/git"
)

const (
	// TODO remove once nothing uses the old appstudio.redhat.com-prefixed label/annotation names anymore
	ScmCredentialsSecretLabelOldName     = "appstudio.redhat.com/credentials"
	ScmSecretHostnameLabelOldName        = "appstudio.redhat.com/scm.host"
	ScmSecretRepositoryAnnotationOldName = "appstudio.redhat.com/scm.repository"

	ScmCredentialsSecretLabel     = "build.konflux-ci.dev/credentials"
	ScmSecretHostnameLabel        = "build.konflux-ci.dev/scm.host"
	ScmSecretRepositoryAnnotation = "build.konflux-ci.dev/scm.repository"
)

type BasicAuthCredentials struct {
	Username string
	Password string
}
type SSHCredentials struct {
	PrivateKey []byte
}
type BasicAuthCredentialsProvider interface {
	GetBasicAuthCredentials(ctx context.Context, component *git.ScmComponent) (*BasicAuthCredentials, error)
}
type BasicAuthCredentialsProviderFunc func(ctx context.Context, component *git.ScmComponent) (*BasicAuthCredentials, error)

func (f BasicAuthCredentialsProviderFunc) GetBasicAuthCredentials(ctx context.Context, component *git.ScmComponent) (*BasicAuthCredentials, error) {
	return f(ctx, component)
}

type SSHCredentialsCredentialsProvider interface {
	GetSSHCredentials(ctx context.Context, component git.ScmComponent) (*SSHCredentials, error)
}
