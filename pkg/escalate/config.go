package escalate

type Config struct {
	KubeConfigFile         string
	KubeConfigOutputFile   string
	VerboseLogging         bool
	Node                   string
	ServiceAccount         string
	Namespace              string
	CheckPermissions       bool
	TokenRequestsSupported bool
	IgnoreOwnPod           bool
}
