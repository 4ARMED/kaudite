package escalate

import (
	"context"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type InterestingPermission struct {
	Verb     string
	Resource string
}

var (
	DefaultInterestingPermissions []InterestingPermission = []InterestingPermission{
		{
			Verb:     "create",
			Resource: "pods",
		},
		{
			Verb:     "update",
			Resource: "pods",
		},
		{
			Verb:     "get",
			Resource: "secrets",
		},
	}
)

// AccessCheck looks for interesting permissions with this token
func (k *Escalate) AccessCheck(ctx context.Context, token *Token, permission InterestingPermission) (bool, *string, error) {
	k.logger.Debug("received AccessCheck", "namespace", token.Namespace, "resource", permission.Resource, "verb", permission.Verb, "tokenValue", token.Value)
	config := &rest.Config{
		Host:            k.kc.Host,
		TLSClientConfig: k.kc.TLSClientConfig,
		BearerToken:     token.Value,
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return false, nil, err
	}

	authClient := client.AuthorizationV1()
	sar := &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: token.Namespace,
				Verb:      permission.Verb,
				Resource:  permission.Resource,
			},
		},
	}

	response, err := authClient.SelfSubjectAccessReviews().Create(ctx, sar, metav1.CreateOptions{})
	if err != nil {
		return false, nil, err
	}
	if response.Status.Allowed {
		k.logger.Debug("allowed", "reason", response.Status.Reason)
		return true, &response.Status.Reason, nil
	}

	return false, nil, nil
}
