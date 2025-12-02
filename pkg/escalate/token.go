package escalate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Token is an abstract wrapper around the two types of Kubernetes service account tokens
// allowing us to retrieve values regardless.
type Token struct {
	Namespace          string
	ServiceAccountName string
	Value              string
}

func (k *Escalate) GetToken(ctx context.Context, pod v1.Pod) (*Token, error) {
	clientset, err := kubernetes.NewForConfig(k.kc)
	if err != nil {
		return nil, err
	}

	tr := &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{
			BoundObjectRef: &authenticationv1.BoundObjectReference{
				Kind:       "Pod",
				APIVersion: "v1",
				Name:       pod.GetName(),
				UID:        pod.GetUID(),
			},
		},
	}

	tokenRequest, err := clientset.CoreV1().ServiceAccounts(pod.GetNamespace()).CreateToken(ctx, pod.Spec.ServiceAccountName, tr, metav1.CreateOptions{})
	if err != nil {
		return nil, err
	}

	return k.NewToken(tokenRequest.Status.Token)
}

func TokenRequestsSupported(clientset *kubernetes.Clientset) bool {
	resources, err := clientset.Discovery().ServerResourcesForGroupVersion("v1")
	if err != nil {
		return false
	}
	for _, resource := range resources.APIResources {
		if resource.Name == "serviceaccounts/token" {
			return true

		}
	}

	return false
}

func (k *Escalate) NewToken(token string) (*Token, error) {
	k.logger.Debug("NewToken", "token", token)
	tokenPayload, err := getPayloadFromToken(token)
	if err != nil {
		return nil, err
	}

	tokenData := make(map[string]interface{})
	err = json.Unmarshal([]byte(tokenPayload), &tokenData)
	if err != nil {
		return nil, err
	}

	namespace := ""
	serviceAccount := ""

	newStyle, ok := tokenData["kubernetes.io"]
	if ok {
		kubernetesClaimGroup := newStyle.(map[string]interface{})
		namespace = kubernetesClaimGroup["namespace"].(string)

		serviceAccountClaim := kubernetesClaimGroup["serviceaccount"].(map[string]interface{})
		serviceAccount = serviceAccountClaim["name"].(string)
	} else {
		namespace = tokenData["kubernetes.io/serviceaccount/namespace"].(string)
		serviceAccount = tokenData["kubernetes.io/serviceaccount/service-account.name"].(string)
	}

	return &Token{
		Namespace:          namespace,
		ServiceAccountName: serviceAccount,
		Value:              token,
	}, nil
}

func getPayloadFromToken(token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("invalid token")
	}

	decodedPayload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	return string(decodedPayload), nil
}
