package store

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
}
