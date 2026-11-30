package kgwbundle

// The legacy mapping of format 0, the bundles of kgwctl v0.1.x.
//
// A format 0 manifest has no formatVersion and decodes into the format 1
// types unchanged: every format 0 field keeps its name, type and meaning,
// and the paths of the archive are the same. Format 0 has no memberLimit,
// so its zero value means "not recorded"; Read still refuses a format 0
// archive over MaxMembers. A bounded format 1 manifest keeps formatVersion,
// so only a v0.1.x bundle reads as format 0.
//
// What format 0 lacks are the inputs format 1 adds for the checks; Missing
// lists them.

// Inputs format 1 adds, as Missing names them.
const (
	// InputNamespaces is the name and labels of each namespace the run
	// collects from.
	InputNamespaces = "namespaces"
	// InputEndpointSlices is the EndpointSlices of the workload and backend
	// namespaces.
	InputEndpointSlices = "endpointslices"
	// InputBackendServices is the Services of the backend namespaces the
	// workload selection adds.
	InputBackendServices = "backend-services"
	// InputServedKinds is the API server's served kinds and discovery
	// failures.
	InputServedKinds = "served-kinds"
	// InputGatewayAPICRDs is the Gateway API CRD metadata: names, served
	// versions, bundle version and channel.
	InputGatewayAPICRDs = "gateway-api-crds"
	// InputCheckProducer is the kgwctl and Snellius versions in the check
	// report.
	InputCheckProducer = "check-producer"
)

// Missing returns the inputs the bundle's format lacks, in a fixed order:
// every Input constant for format 0, and nil for format 1.
func (b *Bundle) Missing() []string {
	if b.manifest.FormatVersion > 0 {
		return nil
	}
	return []string{InputNamespaces, InputEndpointSlices, InputBackendServices, InputServedKinds, InputGatewayAPICRDs, InputCheckProducer}
}
