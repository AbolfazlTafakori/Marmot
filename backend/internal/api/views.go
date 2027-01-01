package api

import "time"

// JSON shapes of backend/api/openapi.yaml. Field names follow the contract;
// the frontend types are generated from the same file.

type errorView struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TOTP     string `json:"totp,omitempty"`
}

type passwordChangeRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

type meView struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	Role               string `json:"role"`
	TOTPEnabled        bool   `json:"totpEnabled"`
	TOTPSetupRequired  bool   `json:"totpSetupRequired,omitempty"`
	MustChangePassword bool   `json:"mustChangePassword,omitempty"`
	CSRFToken          string `json:"csrfToken"`
	Locale             string `json:"locale,omitempty"`
}

type adminView struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	Role        string     `json:"role"`
	TOTPEnabled bool       `json:"totpEnabled"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
}

type adminCreate struct {
	Username           string `json:"username"`
	Password           string `json:"password"`
	Role               string `json:"role"`
	MustChangePassword bool   `json:"mustChangePassword,omitempty"`
}

type nodeStatusView struct {
	NodeID         string           `json:"nodeId"`
	Role           string           `json:"role"`
	Version        string           `json:"version"`
	UptimeSec      int64            `json:"uptimeSec"`
	Sessions       int              `json:"sessions"`
	Streams        int              `json:"streams"`
	BytesIn        uint64           `json:"bytesIn"`
	BytesOut       uint64           `json:"bytesOut"`
	MemoryLimit    int64            `json:"memoryLimit"`
	DialCapacity   int              `json:"dialCapacity"`
	MemoryPressure bool             `json:"memoryPressure"`
	Parallelism    int              `json:"parallelism"`
	CPUPct         float64          `json:"cpuPct"`
	MemPct         float64          `json:"memPct"`
	KernelBBR      bool             `json:"kernelBbr"`
	BestRTTMs      float64          `json:"bestRttMs"`
	BestJitterMs   float64          `json:"bestJitterMs"`
	LossPct        float64          `json:"lossPct"`
	FECRecovered   uint64           `json:"fecRecovered"`
	Peers          []peerHealthView `json:"peers"`
}

type identityView struct {
	NodeID    string `json:"nodeId"`
	PublicKey string `json:"publicKey"`
	JoinToken string `json:"joinToken"`
}

type joinRequest struct {
	JoinToken string `json:"joinToken"`
	Weight    int    `json:"weight,omitempty"`
}

type configDocument struct {
	Redacted bool     `json:"redacted"`
	TOML     string   `json:"toml"`
	Version  string   `json:"version"`
	Warnings []string `json:"warnings,omitempty"`
}

type validationResult struct {
	Valid  bool        `json:"valid"`
	Issues []issueView `json:"issues"`
}

type issueView struct {
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

type splitRoutingView struct {
	SplitDNSListen    string   `json:"splitDnsListen,omitempty"`
	DNSUpstream       string   `json:"dnsUpstream,omitempty"`
	DirectDNSUpstream string   `json:"directDnsUpstream,omitempty"`
	DirectDomains     []string `json:"directDomains,omitempty"`
	DirectCIDRs       []string `json:"directCidrs,omitempty"`
}

type steeringView struct {
	Ports        []portRuleView    `json:"ports"`
	SplitRouting *splitRoutingView `json:"splitRouting,omitempty"`
	// Left as they are when a request omits them.
	MaxConnsPerIP *int                 `json:"maxConnsPerIp,omitempty"`
	Targets       *map[string][]string `json:"targets,omitempty"`
	BypassNote    string               `json:"bypassNote,omitempty"`
	// Read only: what a PUT sends here is ignored.
	ProtectedPorts []int    `json:"protectedPorts"`
	Warnings       []string `json:"warnings,omitempty"`
}

type portRuleView struct {
	Port          int      `json:"port"`
	Class         string   `json:"class"`
	Protocols     []string `json:"protocols"`
	TargetPort    int      `json:"targetPort,omitempty"`
	QuotaBytes    uint64   `json:"quotaBytes,omitempty"`
	RateBps       int64    `json:"rateBps,omitempty"`
	BytesUsed     uint64   `json:"bytesUsed,omitempty"`
	QuotaExceeded bool     `json:"quotaExceeded,omitempty"`
}

type peerView struct {
	ID         string          `json:"id"`
	PublicKey  string          `json:"publicKey"`
	Weight     int             `json:"weight,omitempty"`
	QuotaBytes uint64          `json:"quotaBytes,omitempty"`
	RateBps    int64           `json:"rateBps,omitempty"`
	SourceIPs  []string        `json:"sourceIPs,omitempty"`
	IPv4Pool   []string        `json:"ipv4Pool,omitempty"`
	IPv6Pool   []string        `json:"ipv6Pool,omitempty"`
	IPv6Subnet string          `json:"ipv6Subnet,omitempty"`
	Endpoints  []endpointView  `json:"endpoints"`
	Health     *peerHealthView `json:"health,omitempty"`
	Warnings   []string        `json:"warnings,omitempty"`
}

type endpointView struct {
	Transport   string         `json:"transport"`
	Ports       []int          `json:"ports,omitempty"`
	PortRange   string         `json:"portRange,omitempty"`
	HopInterval string         `json:"hopInterval,omitempty"`
	Direction   string         `json:"direction"`
	Family      string         `json:"family,omitempty"`
	Options     map[string]any `json:"options,omitempty"`
}

type peerHealthView struct {
	ID            string  `json:"id"`
	State         string  `json:"state"`
	ActivePaths   int     `json:"activePaths"`
	RTTMs         float64 `json:"rttMs"`
	LossPct       float64 `json:"lossPct"`
	BytesSent     uint64  `json:"bytesSent"`
	BytesRecv     uint64  `json:"bytesRecv"`
	QuotaBytes    uint64  `json:"quotaBytes,omitempty"`
	RateBps       int64   `json:"rateBps,omitempty"`
	QuotaExceeded bool    `json:"quotaExceeded,omitempty"`
}

type pathView struct {
	ID            string  `json:"id"`
	Local         string  `json:"local"`
	Remote        string  `json:"remote"`
	Transport     string  `json:"transport"`
	Role          string  `json:"role"`
	RTTMs         float64 `json:"rttMs"`
	JitterMs      float64 `json:"jitterMs"`
	LossPct       float64 `json:"lossPct"`
	ThroughputBps int64   `json:"throughputBps"`
	Score         float64 `json:"score"`
}

type trafficSeriesView struct {
	StepSec int64              `json:"stepSec"`
	Points  []trafficPointView `json:"points"`
}

type trafficPointView struct {
	T        time.Time `json:"t"`
	BytesIn  int64     `json:"bytesIn"`
	BytesOut int64     `json:"bytesOut"`
}

type auditPageView struct {
	NextCursor string          `json:"nextCursor,omitempty"`
	Items      []auditItemView `json:"items"`
}

type auditItemView struct {
	At       time.Time `json:"at"`
	Admin    string    `json:"admin"`
	Action   string    `json:"action"`
	Target   string    `json:"target"`
	SourceIP string    `json:"sourceIp,omitempty"`
}

type eventView struct {
	Type string         `json:"type"`
	At   time.Time      `json:"at"`
	Data map[string]any `json:"data,omitempty"`
}
