package cmd

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/4armed/kaudite/pkg/escalate"
	"github.com/spf13/cobra"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

var (
	clusterName = "default-cluster"
	watcherMode bool
)

func Escalate(c *escalate.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:              "escalate",
		TraverseChildren: true,
		Short:            "Attempt to escalate privileges to the cluster",
		Long:             `Attempt to escalate privileges to the cluster`,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := genericclioptions.NewConfigFlags(true)

			restConfig, err := opts.ToRESTConfig()
			if err != nil {
				return err
			}

			clientset, err := kubernetes.NewForConfig(restConfig)
			if err != nil {
				return err
			}

			// Check if TokenRequests API is supported
			c.TokenRequestsSupported = escalate.TokenRequestsSupported(clientset)
			slog.Info("TokenRequest API Status", "enabled", c.TokenRequestsSupported)

			// The beginnings of our output file
			kubeConfigData := clientcmdapi.Config{
				Clusters: map[string]*clientcmdapi.Cluster{clusterName: {
					Server:                   restConfig.Host,
					InsecureSkipTLSVerify:    restConfig.Insecure,
					CertificateAuthorityData: restConfig.CAData,
					CertificateAuthority:     restConfig.CAFile,
				}},
				AuthInfos:      map[string]*clientcmdapi.AuthInfo{},
				Contexts:       map[string]*clientcmdapi.Context{},
				CurrentContext: "",
			}

			e := escalate.NewEscalate(c, slog.Default(), restConfig, kubeConfigData)

			// Pods appearing on this channel will be processed and any secrets
			// added to the secrets channel
			pods := make(chan v1.Pod)

			// Tokens added to this channel will be written out to the kubeconfig file
			tokens := make(chan *escalate.Token)

			// This count will be incremented when an entry is added to the kubeconfig file
			count := 0

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			go e.ProcessTokens(ctx, clusterName, tokens, &count)

			slog.Debug("starting GetSecretsFromPods", "node", c.Node, "namespace", c.Namespace, "serviceAccount", c.ServiceAccount, "ignoreOwnPod", c.IgnoreOwnPod)
			go e.ProcessPods(ctx, pods, tokens)

			listOptions := metav1.ListOptions{}
			if c.Node != "" {
				listOptions.FieldSelector = "spec.nodeName=" + c.Node
			}

			// Fetch the current pods we can see with our creds
			api := clientset.CoreV1().Pods("")
			podList, err := api.List(ctx, listOptions)
			if err != nil {
				return err
			}

			// Push existing pods into channel to be processed
			for _, pod := range podList.Items {
				pods <- pod
			}

			// If we are in watch mode don't exit and keep looking for pods
			if watcherMode {
				slog.Info("watching for new pods")
				listOptions.ResourceVersion = podList.ListMeta.ResourceVersion

				watcher, err := api.Watch(ctx, listOptions)
				if err != nil {
					return err
				}
				ch := watcher.ResultChan()

				for {
					event := <-ch
					pod, ok := event.Object.(*v1.Pod)
					if !ok {
						return err
					}
					pods <- *pod
				}
			}

			slog.Info(fmt.Sprintf("wrote %d kubeconfig entries to %s", count, c.KubeConfigOutputFile))

			return nil
		},
	}

	cmd.Flags().StringVarP(&c.KubeConfigOutputFile, "output-file", "o", "kaudite.yaml", "The kubeconfig file to write out to (will be overwritten)")
	cmd.Flags().StringVarP(&c.Namespace, "namespace", "n", "", "The namespace to read secrets from")
	cmd.Flags().StringVarP(&c.ServiceAccount, "service-account", "s", "", "The specific service-account to pillage, default is to get all")
	cmd.Flags().StringVar(&c.Node, "node", "", "Node to process secrets for. By default we'll try all secrets, even if they're not on our node.")
	cmd.Flags().BoolVarP(&c.CheckPermissions, "check-permissions", "p", true, "Check any service account tokens for interesting permissions (pod [create/update], secret [get])")
	cmd.Flags().BoolVarP(&watcherMode, "watch", "w", false, "After listing/getting the requested object, watch for changes")
	cmd.Flags().BoolVar(&c.IgnoreOwnPod, "ignore-own-pod", true, "Skip processing the pod we're running in")

	return cmd
}
