/*
Copyright © 2024 4ARMED Limited <code@4armed.com>
*/
package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/cli-runtime/pkg/printers"
	"k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/yaml"
)

type APIResource struct {
	metav1.APIResource
	Group     string `json:"group" protobuf:"bytes,8,opt,name=group"`
	Preferred bool   `json:"preferred"`
}

var (
	apiResources      = []APIResource{}
	apiVersions       = []string{}
	preferredVersions = map[string]string{}

	// IceKube additional verbs
	additionalVerbs = map[string][]string{
		"roles":           {"bind", "escalate"},
		"clusterroles":    {"bind", "escalate"},
		"serviceaccounts": {"impersonate"},
		"users":           {"impersonate"},
		"groups":          {"impersonate"},
	}

	hasUsers   = false
	hasGroups  = false
	hasSigners = false
)

type Metadata struct {
	KubeVersion       string            `json:"kube_version"`
	ContextName       string            `json:"context_name"`
	ApiVersions       []string          `json:"api_versions"`
	PreferredVersions map[string]string `json:"preferred_versions"`
	ApiResources      []APIResource     `json:"api_resources"`
}

type DumpOptions struct {
	ConfigFlags *genericclioptions.ConfigFlags
	PrintFlags  *genericclioptions.PrintFlags

	CreateDirectory bool
	OutputDirectory string

	SkipVersions []string
	SkipMetadata bool

	SplitOnKind      bool
	SplitOnNamespace bool

	genericiooptions.IOStreams
}

// dumpCmd represents the dump command
func Dump() *cobra.Command {
	o := &DumpOptions{
		ConfigFlags: genericclioptions.NewConfigFlags(true),
		PrintFlags:  genericclioptions.NewPrintFlags("").WithDefaultOutput("json").WithTypeSetter(scheme.Scheme),
		IOStreams:   genericclioptions.IOStreams{In: os.Stdin, Out: os.Stdout, ErrOut: os.Stderr},
	}

	cmd := &cobra.Command{
		Use:   "dump",
		Short: "Dump the cluster configuration",
		Long:  `Dump pre-defined objects from the cluster to local files.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.Run()
		},
	}

	cmd.Flags().BoolVarP(&o.CreateDirectory, "create-directory", "c", true, "Create output directory if it does not exist")
	cmd.Flags().StringVarP(&o.OutputDirectory, "directory", "d", ".", "Output directory")
	cmd.Flags().StringArrayVarP(&o.SkipVersions, "skip-api-versions", "x", []string{}, "Skip resources with the specified versions. e.g. clientsecret.supervisor.pinniped.dev/v1alpha1")
	cmd.Flags().BoolVarP(&o.SkipMetadata, "skip-metadata", "m", false, "Skip IceKube metadata in the output")
	cmd.Flags().BoolVar(&o.SplitOnKind, "split-kind", false, "Split output into directories based on kind")
	cmd.Flags().BoolVar(&o.SplitOnNamespace, "split-ns", false, "Split output into directories based on namespace")
	o.ConfigFlags.AddFlags(cmd.PersistentFlags())
	o.PrintFlags.AddFlags(cmd)

	return cmd
}

func (o *DumpOptions) Run() error {
	printer, err := o.PrintFlags.ToPrinter()
	if err != nil {
		return err
	}

	restConfig, err := o.ConfigFlags.ToRESTConfig()
	if err != nil {
		return err
	}
	restConfig.UserAgent = "4ARMED Security Testing (https://www.4armed.com/)"

	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return err
	}

	versionInfo, err := clientset.ServerVersion()
	if err != nil {
		return err
	}

	groupErr := &discovery.ErrGroupDiscoveryFailed{}
	groupList, err := clientset.ServerGroups()
	if err != nil {
		if errors.Is(err, groupErr) {
			slog.Warn("group discovery failed, skipping", "error", err)
		}
		return err
	}

	slog.Debug("retrieved groups", "groups", len(groupList.Groups))

	for i := 0; i < len(groupList.Groups); i++ {
		group := groupList.Groups[i]
		slog.Debug("processing group", "name", group.Name, "versions", len(group.Versions), "preferred", group.PreferredVersion.Version)

		for _, version := range group.Versions {
			apiVersions = append(apiVersions, version.GroupVersion)
		}

		if group.Name != "" {
			preferredVersions[group.Name] = group.PreferredVersion.Version
		}
	}

	apiResourceList := []*metav1.APIResourceList{}

	for _, apiVersion := range apiVersions {
		list, err := clientset.DiscoveryClient.ServerResourcesForGroupVersion(apiVersion)
		if err != nil {
			slog.Warn("error fetching resources", "apiVersion", apiVersion, "error", err)
			continue
		}

		apiResourceList = append(apiResourceList, list)
	}

	slog.Debug("retrieved resources", "resources", len(apiResourceList))

	for i := 0; i < len(apiResourceList); i++ {
		apiResource := apiResourceList[i]
		for _, r := range apiResource.APIResources {
			var name string

			if r.Group == "" {
				name = r.Name
				r.Group = apiResource.GroupVersion
			} else {
				name = fmt.Sprintf("%s.%s", r.Name, r.Group)
			}

			if len(o.SkipVersions) > 0 {
				var skip bool
				for _, skipVersion := range o.SkipVersions {
					if name == skipVersion {
						slog.Debug("skipping object", "name", name)
						skip = true
					}
				}

				if skip {
					continue
				}
			}

			if verbs, ok := additionalVerbs[r.Name]; ok {
				r.Verbs = append(r.Verbs, verbs...)
			}

			switch r.Kind {
			case "User":
				hasUsers = true
			case "Group":
				hasGroups = true
			case "Signer":
				hasSigners = true
			}

			apiResources = append(apiResources, APIResource{
				APIResource: r,
				Group:       r.Group,
				Preferred:   preferredVersions[r.Group] == r.Version,
			})

			slog.Debug("fetching object", "name", name, "verbs", r.Verbs, "name", r.Name, "groupVersion", apiResource.GroupVersion, "group", r.Group)

			var hasList bool
			for _, verb := range r.Verbs {
				if verb == "list" {
					hasList = true
					break
				}
			}

			if !hasList {
				slog.Debug("skipping object", "name", name, "reason", "no list verb")
				continue
			}

			builder := resource.NewBuilder(o.ConfigFlags).Unstructured()

			if r.Namespaced {
				obj, err := builder.
					AllNamespaces(true).
					ResourceTypeOrNameArgs(true, name).
					Do().
					Object()
				if err != nil {
					slog.Error("error fetching object", "name", name, "error", err)
					continue
				}

				filename := fmt.Sprintf("%s.%s", name, *o.PrintFlags.OutputFormat)
				err = o.PrintObj(printer, obj, &filename)
				if err != nil {
					slog.Error("error printing object", "name", name, "error", err)
					continue
				}
			} else {
				obj, err := builder.ResourceTypeOrNameArgs(true, name).Do().Object()
				if err != nil {
					slog.Error("error fetching object", "name", name, "error", err)
					continue
				}

				filename := fmt.Sprintf("%s.%s", name, *o.PrintFlags.OutputFormat)
				err = o.PrintObj(printer, obj, &filename)
				if err != nil {
					slog.Error("error printing object", "name", name, "error", err)
					continue
				}
			}
		}
	}

	// Add manual resources for IceKube
	if !hasUsers {
		r := APIResource{
			APIResource: metav1.APIResource{
				Name:       "users",
				Namespaced: false,
				Kind:       "User",
				Verbs:      []string{"impersonate"},
			},
			Group:     "",
			Preferred: true,
		}

		apiResources = append(apiResources, r)
	}

	if !hasGroups {
		r := APIResource{
			APIResource: metav1.APIResource{
				Name:       "groups",
				Namespaced: false,
				Kind:       "Group",
				Verbs:      []string{"impersonate"},
			},
			Group:     "",
			Preferred: true,
		}

		apiResources = append(apiResources, r)
	}

	if !hasSigners {
		r := APIResource{
			APIResource: metav1.APIResource{
				Name:       "signers",
				Namespaced: false,
				Kind:       "Signer",
				Verbs:      []string{"approve", "sign"},
			},
			Group:     "certificates.k8s.io/v1",
			Preferred: true,
		}

		apiResources = append(apiResources, r)
	}

	if !o.SkipMetadata {
		c, err := o.ConfigFlags.ToRawKubeConfigLoader().RawConfig()
		if err != nil {
			return err
		}

		metadata := Metadata{
			KubeVersion:       versionInfo.GitVersion,
			ContextName:       c.CurrentContext,
			ApiResources:      apiResources,
			ApiVersions:       apiVersions,
			PreferredVersions: preferredVersions,
		}

		var m []byte

		switch *o.PrintFlags.OutputFormat {
		case "yaml":
			m, err = yaml.Marshal(metadata)
			if err != nil {
				return err
			}
		default:
			m, err = json.MarshalIndent(metadata, "", "  ")
			if err != nil {
				return err
			}
		}

		filename := fmt.Sprintf("%s.%s", "_metadata", *o.PrintFlags.OutputFormat)
		err = o.PrintObj(printer, m, &filename)
		if err != nil {
			return err
		}
	}

	return nil
}

func (o *DumpOptions) PrintObj(printer printers.ResourcePrinter, obj interface{}, filename *string) error {
	if o.PrintFlags.OutputFormat == nil {
		return errors.New("no output format specified")
	}

	subDir := ""

	switch obj := obj.(type) {
	case runtime.Object:

		switch obj := obj.(type) {
		case *unstructured.UnstructuredList:
			// If splitting is enabled, group items and write each group to a file
			if o.SplitOnKind || o.SplitOnNamespace {
				// Extract the resource name (plural) from the filename if available
				var resourceName string
				if filename != nil {
					// Extract base name without extension (e.g., "pods.json" -> "pods")
					baseName := *filename
					if idx := strings.LastIndex(baseName, "."); idx != -1 {
						resourceName = baseName[:idx]
					} else {
						resourceName = baseName
					}
				}

				// Group items by namespace and/or kind
				// Key format: "namespace/kind" or "namespace" or "kind"
				groups := make(map[string]*unstructured.UnstructuredList)

				for _, item := range obj.Items {
					ns := item.GetNamespace()
					if ns == "" {
						ns = "default"
					}

					kind := strings.ToLower(item.GetKind())

					// Create a key for grouping
					// Always group by both namespace and kind, but directory structure depends on flags
					var groupKey string
					if o.SplitOnNamespace && o.SplitOnKind {
						// Group by namespace and kind: namespace/kind
						groupKey = fmt.Sprintf("%s/%s", ns, kind)
					} else if o.SplitOnNamespace {
						// Group by namespace and kind, but only create namespace subdirs: namespace/kind
						groupKey = fmt.Sprintf("%s/%s", ns, kind)
					} else {
						// Group by kind only: kind
						groupKey = kind
					}

					// Initialize the group if it doesn't exist
					if groups[groupKey] == nil {
						groups[groupKey] = &unstructured.UnstructuredList{
							Object: obj.Object,
							Items:  []unstructured.Unstructured{},
						}
					}

					// Add item to the appropriate group
					groups[groupKey].Items = append(groups[groupKey].Items, item)
				}

				// Write each group to a file
				for groupKey, groupList := range groups {
					if len(groupList.Items) == 0 {
						continue
					}

					// Determine subdirectory and filename
					var fileSubDir string
					var fileResourceName string

					if o.SplitOnNamespace && o.SplitOnKind {
						// Format: namespace/kind/filename
						parts := strings.Split(groupKey, "/")
						fileSubDir = path.Join(parts[0], parts[1])
						// Use resource name if available, otherwise fall back to kind
						if resourceName != "" {
							fileResourceName = resourceName
						} else {
							fileResourceName = parts[1]
						}
					} else if o.SplitOnNamespace {
						// Format: namespace/filename (use resource name for filename)
						parts := strings.Split(groupKey, "/")
						fileSubDir = parts[0]
						// Use resource name if available, otherwise fall back to kind
						if resourceName != "" {
							fileResourceName = resourceName
						} else {
							fileResourceName = parts[1]
						}
					} else {
						// Format: kind/filename
						fileSubDir = groupKey
						// Use resource name if available, otherwise fall back to kind
						if resourceName != "" {
							fileResourceName = resourceName
						} else {
							fileResourceName = groupKey
						}
					}

					// Determine filename (use resource name which is plural)
					fileFilename := fmt.Sprintf("%s.%s", fileResourceName, *o.PrintFlags.OutputFormat)

					writer, err := setupWriter(o.OutputDirectory, o.CreateDirectory, o.Out, fileSubDir, fileFilename)
					if err != nil {
						return err
					}

					err = printer.PrintObj(sanitizeObject(groupList), writer)
					if err != nil {
						return err
					}
				}
			} else {
				// If splitting is disabled, print the entire list to a single file
				if filename == nil {
					return fmt.Errorf("filename required when splitting is disabled")
				}

				writer, err := setupWriter(o.OutputDirectory, o.CreateDirectory, o.Out, subDir, *filename)
				if err != nil {
					return err
				}

				err = printer.PrintObj(sanitizeObject(obj), writer)
				if err != nil {
					return err
				}
			}
		default:
			// Handle non-list runtime objects
			if filename == nil {
				return fmt.Errorf("filename required for non-list objects")
			}

			writer, err := setupWriter(o.OutputDirectory, o.CreateDirectory, o.Out, subDir, *filename)
			if err != nil {
				return err
			}

			err = printer.PrintObj(sanitizeObject(obj), writer)
			if err != nil {
				return err
			}
		}

	default:
		b, ok := obj.([]byte)
		if !ok {
			return fmt.Errorf("unexpected type %T", obj)
		}

		if filename == nil {
			return fmt.Errorf("filename required for byte array")
		}

		writer, err := setupWriter(o.OutputDirectory, o.CreateDirectory, o.Out, subDir, *filename)
		if err != nil {
			return err
		}

		_, err = writer.Write(b)
		if err != nil {
			return err
		}
	}

	return nil
}

// Modelled on kubectl clusterinfo_dump.go
func setupWriter(dir string, createDirectory bool, defaultWriter io.Writer, subDir string, filename string) (io.Writer, error) {
	if len(dir) == 0 || dir == "-" {
		return defaultWriter, nil
	}

	fullDir := path.Join(dir, subDir)

	if _, err := os.Stat(fullDir); os.IsNotExist(err) {
		if !createDirectory {
			return nil, err
		}

		err = os.MkdirAll(fullDir, 0700)
		if err != nil {
			return nil, err
		}
	}

	fp := path.Join(fullDir, filename)

	return os.Create(fp)
}

func sanitizeObject(obj runtime.Object) runtime.Object {
	switch obj := obj.(type) {
	case *unstructured.UnstructuredList:
		for _, item := range obj.Items {
			gvk := item.GroupVersionKind()
			if gvk.Group == "" && gvk.Kind == "Secret" {
				item.Object["data"] = nil
			}
		}

		return obj
	case *unstructured.Unstructured:
		gvk := obj.GroupVersionKind()
		if gvk.Group == "" && gvk.Kind == "Secret" {
			obj.Object["data"] = nil
		}

		return obj
	default:
		return obj
	}
}
