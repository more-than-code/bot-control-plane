package store

import "github.com/more-than-code/bot-control-plane/api/internal/regions"

// HostSpecs is what a host is made of, as its agent reports it in the hello
// (agent-protocol v1.39, api-v1 v1.110). A nil field is one the host could
// not tell. The texts come from the host: show them as plain text only.
type HostSpecs struct {
	Machine  *string `json:"machine"`
	CPUModel *string `json:"cpu_model"`
	CPUs     *int    `json:"cpus"`
	CPUMHz   *int    `json:"cpu_mhz"`
	// MemoryBytes is the memory the system can use (MemTotal), the figure
	// the memory percentage is measured against.
	MemoryBytes *int64  `json:"memory_bytes"`
	OSName      *string `json:"os_name"`
	Kernel      *string `json:"kernel"`
	// Provider is aws, gcp, azure, alibaba, or other for a machine that names
	// its hardware and is at none of them (api-v1 v1.132).
	Provider *string `json:"provider"`
	// Region is the provider's own code, such as ap-southeast-2.
	Region *string `json:"region"`
	// Place is the region's place, set when a Host is answered. The stores
	// keep it null.
	Place *regions.Place `json:"place"`
}
