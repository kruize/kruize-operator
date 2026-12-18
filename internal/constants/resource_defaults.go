package constants

// OperandServiceAccount is the ServiceAccount the operand pods run as. It is
// created, along with its cluster grants, as a static bundle object in
// config/rbac-kruize/ - the operator never creates it.
const OperandServiceAccount = "kruize-sa"

// Default resource values for Kruize components

// Database resource defaults for OpenShift
// NOTE: For Minikube/Kind clusters, no default resource limits/requests are applied
// for the database unless explicitly specified in the CR.
// This allows for more flexible resource allocation in local development environments.
const (
	// DefaultDBCPURequest is the default CPU request for the database
	DefaultDBCPURequest = "0.5"
	// DefaultDBCPULimit is the default CPU limit for the database
	DefaultDBCPULimit = "0.5"
	// DefaultDBMemoryRequest is the default memory request for the database
	DefaultDBMemoryRequest = "100Mi"
	// DefaultDBMemoryLimit is the default memory limit for the database
	DefaultDBMemoryLimit = "100Mi"
)

// Kruize application resource defaults for OpenShift
// NOTE: For Minikube/Kind clusters, no default resource limits/requests are applied
// for the Kruize application unless explicitly specified in the CR.
// This allows for more flexible resource allocation in local development environments.
const (
	// DefaultKruizeCPURequest is the default CPU request for Kruize application
	DefaultKruizeCPURequest = "0.7"
	// DefaultKruizeCPULimit is the default CPU limit for Kruize application
	DefaultKruizeCPULimit = "0.7"
	// DefaultKruizeMemoryRequest is the default memory request for Kruize application
	DefaultKruizeMemoryRequest = "768Mi"
	// DefaultKruizeMemoryLimit is the default memory limit for Kruize application
	DefaultKruizeMemoryLimit = "768Mi"
)

// PVC defaults. The operator creates only the claim - no PersistentVolume and no
// StorageClass - so the storage class is left unset and the cluster's default
// provisions the volume. Admins override both via spec.persistentVolumeClaim.
const (
	// DefaultPVCStorageSize is the storage requested for the Kruize DB claim
	DefaultPVCStorageSize = "1Gi"
)
