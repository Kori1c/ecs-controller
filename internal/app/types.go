package app

import "time"

// BeijingLocation is Alibaba Cloud CDT's billing timezone (UTC+8).
var BeijingLocation = time.FixedZone("Asia/Shanghai", 8*3600)

func BillingNow(now time.Time) time.Time {
	return now.In(BeijingLocation)
}

type ScheduleWindow struct {
	Days  string `json:"days"`
	Start string `json:"start"`
	End   string `json:"end"`
}
type AccountGroup struct {
	Owner                    string           `json:"-"`
	Windows                  []ScheduleWindow `json:"windows,omitempty"`
	PoolAlias                string           `json:"poolAlias,omitempty"`
	GroupKey                 string           `json:"groupKey"`
	AccessKeyID              string           `json:"AccessKeyId"`
	AccessKeySecret          string           `json:"AccessKeySecret"`
	RegionID                 string           `json:"regionId"`
	SiteType                 string           `json:"siteType"`
	MaxTraffic               float64          `json:"maxTraffic"`
	Remark                   string           `json:"remark"`
	ScheduleEnabled          bool             `json:"scheduleEnabled"`
	ScheduleMode             string           `json:"scheduleMode,omitempty"` // "daily" (default) or "cron"
	ScheduleStartEnabled     bool             `json:"scheduleStartEnabled"`
	ScheduleStopEnabled      bool             `json:"scheduleStopEnabled"`
	StartTime                string           `json:"startTime"`
	StopTime                 string           `json:"stopTime"`
	ScheduleWeekdays         string           `json:"scheduleWeekdays,omitempty"` // comma-separated 0(Sun)..6(Sat), empty = all days
	StartCron                string           `json:"startCron,omitempty"`
	StopCron                 string           `json:"stopCron,omitempty"`
	ScheduleBlockedByTraffic bool             `json:"scheduleBlockedByTraffic"`
	BalanceAlertThreshold    float64          `json:"balanceAlertThreshold,omitempty"`
	MonthlyBudgetLimit       float64          `json:"monthlyBudgetLimit,omitempty"`
	BudgetAction             string           `json:"budgetAction,omitempty"` // notify_only, stop_and_notify, budget_unbind_eip or budget_block_sg
	BudgetExtrapolate        bool             `json:"budgetExtrapolate,omitempty"`
}

type Account struct {
	ID                       int64
	AccessKeyID              string
	AccessKeySecret          string
	RegionID                 string
	InstanceID               string
	MaxTraffic               float64
	ScheduleEnabled          bool
	ScheduleMode             string
	ScheduleStartEnabled     bool
	ScheduleStopEnabled      bool
	StartTime                string
	StopTime                 string
	ScheduleWeekdays         string
	StartCron                string
	StopCron                 string
	TrafficUsed              float64
	TrafficBillingMonth      string
	InstanceStatus           string
	UpdatedAt                int64
	LastKeepAliveAt          int64
	AutoStartBlocked         bool
	ScheduleLastStartDate    string
	ScheduleLastStopDate     string
	ScheduleStopActive       bool
	ScheduleBlockedByTraffic bool
	Remark                   string
	SiteType                 string
	GroupKey                 string
	InstanceName             string
	InstanceType             string
	InstanceChargeType       string
	SpotStrategy             string
	SpotPriceLimit           float64
	InternetBandwidth        int
	PublicIP                 string
	PublicIPMode             string
	EIPAllocationID          string
	EIPAddress               string
	EIPManaged               bool
	PrivateIP                string
	VPCID                    string
	VSwitchID                string
	SecurityGroupID          string
	ZoneID                   string
	CPU                      int
	Memory                   int
	OSName                   string
	StoppedMode              string
	HealthStatus             string
	TrafficAPIStatus         string
	TrafficAPIMessage        string
	ProtectionSuspended      bool
	ProtectionSuspendReason  string
	ProtectionNotifiedAt     int64
	SoftBreakerState         string
	SoftBreakerMeta          string
	BalanceAlertedAt         int64
	BudgetAlertedAt          int64
	LastSeenAt               int64
	MissingCount             int
	MissingSince             int64
	CloudPresence            string
	IsDeleted                int
	PreferredStopMode        string
	SortOrder                int
}

type KeepaliveRule struct {
	AccountID   int64  `json:"accountId"`
	Enabled     bool   `json:"enabled"`
	StartTime   string `json:"startTime"`
	EndTime     string `json:"endTime"`
	StartDay    int    `json:"startDay"`
	EndDay      int    `json:"endDay"`
	LastCheckAt int64  `json:"lastCheckAt"`
	LastStartAt int64  `json:"lastStartAt"`
	LastStopAt  int64  `json:"lastStopAt"`
	LastNote    string `json:"lastNote"`
	UpdatedAt   int64  `json:"updatedAt"`
	InWindow    bool   `json:"inWindow,omitempty"`
	YieldedTo   string `json:"yieldedTo,omitempty"`
}

type InstanceOwner struct {
	Kind         string `json:"kind"` // "free" | "keepalive" | "shift" | "balance" | "failover" | "runtime"
	GroupID      int64  `json:"groupId,omitempty"`
	GroupName    string `json:"groupName,omitempty"`
	GroupEnabled bool   `json:"groupEnabled,omitempty"`
	Duty         bool   `json:"duty,omitempty"`
	Label        string `json:"label"`
}

type DNSRecord struct {
	ID         int64  `json:"id"`
	Record     string `json:"record"`
	TargetKind string `json:"targetKind"` // "" | "account" | "group"
	TargetID   int64  `json:"targetId"`
	TargetName string `json:"targetName,omitempty"`
	Proxied    bool   `json:"proxied"`
	TTL        int    `json:"ttl"`
	LastIP     string `json:"lastIp"`
	LastStatus string `json:"lastStatus"`
	LastError  string `json:"lastError,omitempty"`
	LastAt     int64  `json:"lastAt"`
	SortOrder  int    `json:"sortOrder"`
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
}

type EIPProfile struct {
	AllocationID               string `json:"allocationId"`
	IPAddress                  string `json:"ipAddress"`
	RegionID                   string `json:"regionId"`
	ISP                        string `json:"isp"`
	InternetChargeType         string `json:"internetChargeType"`
	ChargeType                 string `json:"chargeType"`
	Bandwidth                  string `json:"bandwidth"`
	AllocBandwidth             string `json:"allocBandwidth"`
	Netmode                    string `json:"netmode"`
	Name                       string `json:"name"`
	ResourceGroupID            string `json:"resourceGroupId"`
	DeletionProtection         bool   `json:"deletionProtection"`
	Status                     string `json:"status"`
	InstanceID                 string `json:"instanceId"`
	InstanceType               string `json:"instanceType"`
	BandwidthPackageID         string `json:"bandwidthPackageId"`
	BandwidthPackageName       string `json:"bandwidthPackageName"`
	BandwidthPackageBandwidth  string `json:"bandwidthPackageBandwidth"`
	BandwidthPackageChargeType string `json:"bandwidthPackageChargeType"`
	HasReservationData         bool   `json:"hasReservationData"`
}

type EIPStep struct {
	Time    int64  `json:"time"`
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

type EIPReplacement struct {
	ID                 int64      `json:"id"`
	AccountID          int64      `json:"accountId"`
	InstanceID         string     `json:"instanceId"`
	RegionID           string     `json:"regionId"`
	State              string     `json:"state"`
	KeepOld            bool       `json:"keepOld"`
	OldAllocationID    string     `json:"oldAllocationId"`
	OldIP              string     `json:"oldIp"`
	NewAllocationID    string     `json:"newAllocationId"`
	NewIP              string     `json:"newIp"`
	BandwidthPackageID string     `json:"bandwidthPackageId"`
	OldLeftPackage     bool       `json:"oldLeftPackage"`
	NewJoinedPackage   bool       `json:"newJoinedPackage"`
	ClientToken        string     `json:"-"`
	Profile            EIPProfile `json:"profile"`
	Steps              []EIPStep  `json:"steps"`
	LastError          string     `json:"lastError"`
	Attempts           int        `json:"attempts"`
	RetryAt            int64      `json:"retryAt"`
	CreatedAt          int64      `json:"createdAt"`
	UpdatedAt          int64      `json:"updatedAt"`
}

type TrafficProbe struct {
	ID                     int64   `json:"id"`
	AccountID              int64   `json:"accountId"`
	InstanceID             string  `json:"instanceId"`
	TokenHash              string  `json:"-"`
	TokenEncrypted         string  `json:"-"`
	Token                  string  `json:"token,omitempty"`
	Enabled                bool    `json:"enabled"`
	NetMode                string  `json:"netMode"`
	InterfaceName          string  `json:"iface"`
	BillingMonth           string  `json:"billingMonth"`
	TxBytes                float64 `json:"txBytes"`
	RxBytes                float64 `json:"rxBytes"`
	MonthlyBytes           float64 `json:"monthlyBytes"`
	PeakBytes              float64 `json:"peakBytes"`
	CalibrationOffsetBytes float64 `json:"calibrationOffsetBytes"`
	EffectiveGB            float64 `json:"effectiveGb"`
	OutlierIgnored         bool    `json:"outlierIgnored,omitempty"`
	LastRateBps            float64 `json:"lastRateBps"`
	Hostname               string  `json:"hostname"`
	Source                 string  `json:"source"`
	LastReportAt           int64   `json:"lastReportAt"`
	Online                 bool    `json:"online"`
	CreatedAt              int64   `json:"createdAt"`
	UpdatedAt              int64   `json:"updatedAt"`
}

type SpotTemplate struct {
	ID                int64   `json:"id"`
	AccountID         int64   `json:"accountId"`
	GroupKey          string  `json:"groupKey"`
	InstanceID        string  `json:"instanceId"`
	Enabled           bool    `json:"enabled"`
	RegionID          string  `json:"regionId"`
	ZoneID            string  `json:"zoneId"`
	InstanceType      string  `json:"instanceType"`
	ImageID           string  `json:"imageId"`
	OSKey             string  `json:"osKey"`
	InstanceName      string  `json:"instanceName"`
	VPCID             string  `json:"vpcId"`
	VSwitchID         string  `json:"vswitchId"`
	SecurityGroupID   string  `json:"securityGroupId"`
	DiskCategory      string  `json:"systemDiskCategory"`
	DiskSize          int     `json:"systemDiskSize"`
	Bandwidth         int     `json:"internetMaxBandwidthOut"`
	PublicIPMode      string  `json:"publicIpMode"`
	EIPAllocationID   string  `json:"eipAllocationId"`
	SpotStrategy      string  `json:"spotStrategy"`
	SpotPriceLimit    float64 `json:"spotPriceLimit"`
	SpotDuration      int     `json:"spotDuration"`
	LoginPort         int     `json:"loginPort"`
	ClientCIDR        string  `json:"clientCidrIp"`
	LoginPassword     string  `json:"-"`
	CooldownSeconds   int     `json:"cooldownSeconds"`
	MaxRebuildsPerDay int     `json:"maxRebuildsPerDay"`
	RebuildsToday     int     `json:"rebuildsToday"`
	LastRebuildDate   string  `json:"lastRebuildDate"`
	LastRebuildAt     int64   `json:"lastRebuildAt"`
	LastError         string  `json:"lastError"`
	CreatedAt         int64   `json:"createdAt"`
	UpdatedAt         int64   `json:"updatedAt"`
}

type RotationPlan struct {
	Port              int     `json:"port"`
	Grace             int     `json:"grace"`
	Warm              int     `json:"warm"`
	Cooldown          int     `json:"cooldown"`
	Hours             []int64 `json:"hours"`
	Simulate          bool    `json:"simulate"`
	Cycle             string  `json:"cycle,omitempty"`       // "day" | "month"
	WindowStart       string  `json:"windowStart,omitempty"` // "HH:MM"
	WindowEnd         string  `json:"windowEnd,omitempty"`   // "HH:MM" (supports 24:00 & cross-midnight)
	EvalIntervalHours int     `json:"evalIntervalHours,omitempty"`
	FailoverEnabled   *bool   `json:"failoverEnabled,omitempty"`
}
type RotationGroup struct {
	Plan              RotationPlan     `json:"plan"`
	FallbackIP        string           `json:"fallbackIp,omitempty"`
	ID                int64            `json:"id"`
	Name              string           `json:"name"`
	Mode              string           `json:"mode"` // "shift" | "balance" | "failover" | "runtime"
	Enabled           bool             `json:"enabled"`
	ShiftHours        int              `json:"shiftHours"`
	BalanceDiffGB     float64          `json:"balanceDiffGb"`
	Cycle             string           `json:"cycle,omitempty"`
	WindowStart       string           `json:"windowStart,omitempty"`
	WindowEnd         string           `json:"windowEnd,omitempty"`
	EvalIntervalHours int              `json:"evalIntervalHours,omitempty"`
	DomainRecord      string           `json:"domainRecord"`
	DNSMode           string           `json:"dnsMode"` // "single_active" | "round_robin"
	DNSProxied        bool             `json:"dnsProxied"`
	ActiveAccountID   int64            `json:"activeAccountId"`
	LastSwitchAt      int64            `json:"lastSwitchAt"`
	LastSwitchNote    string           `json:"lastSwitchNote"`
	NextSwitchAt      int64            `json:"nextSwitchAt,omitempty"`
	NextEvalAt        int64            `json:"nextEvalAt,omitempty"`
	Phase             string           `json:"phase,omitempty"`
	BoundDomains      []string         `json:"boundDomains,omitempty"`
	Members           []RotationMember `json:"members"`
	CreatedAt         int64            `json:"createdAt"`
	UpdatedAt         int64            `json:"updatedAt"`
}

type RotationMember struct {
	ID            int64   `json:"id"`
	RotationID    int64   `json:"rotationId"`
	AccountID     int64   `json:"accountId"`
	Priority      int     `json:"priority"`
	SlotName      string  `json:"slotName,omitempty"`
	Hours         float64 `json:"hours,omitempty"`
	StartTime     string  `json:"startTime,omitempty"`
	EndTime       string  `json:"endTime,omitempty"`
	StartDay      int     `json:"startDay,omitempty"`
	EndDay        int     `json:"endDay,omitempty"`
	OffAction     string  `json:"offAction,omitempty"` // "keep" | "stop"
	Disabled      bool    `json:"disabled,omitempty"`
	Enabled       *bool   `json:"enabled,omitempty"`
	InstanceID    string  `json:"instanceId,omitempty"`
	InstanceName  string  `json:"instanceName,omitempty"`
	Remark        string  `json:"remark,omitempty"`
	RegionID      string  `json:"regionId,omitempty"`
	PublicIP      string  `json:"publicIp,omitempty"`
	Status        string  `json:"status,omitempty"`
	TrafficUsed   float64 `json:"trafficUsed,omitempty"`
	MaxTraffic    float64 `json:"maxTraffic,omitempty"`
	TrafficLocked bool    `json:"trafficLocked,omitempty"`
}

type APIKeyRecord struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	KeyPrefix  string `json:"keyPrefix"`
	Scopes     string `json:"scopes"` // "read" or "read,control"
	LastUsedAt int64  `json:"lastUsedAt"`
	CreatedAt  int64  `json:"createdAt"`
	RevokedAt  int64  `json:"revokedAt"`
}

type SessionRecord struct {
	ID        string `json:"id"`
	IDPrefix  string `json:"idPrefix"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Current   bool   `json:"current"`
}

type EcsTask struct {
	TaskID        string         `json:"task_id"`
	PreviewID     string         `json:"preview_id"`
	GroupKey      string         `json:"account_group_key"`
	RegionID      string         `json:"region_id"`
	InstanceType  string         `json:"instance_type"`
	Status        string         `json:"status"`
	Step          string         `json:"step"`
	ErrorMessage  string         `json:"error_message"`
	InstanceID    string         `json:"instance_id"`
	PublicIP      string         `json:"public_ip"`
	LoginUser     string         `json:"login_user"`
	LoginPassword string         `json:"login_password,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

type EcsPreview struct {
	Account           map[string]any `json:"account"`
	RegionID          string         `json:"regionId"`
	ZoneID            string         `json:"zoneId"`
	InstanceType      string         `json:"instanceType"`
	InstanceName      string         `json:"instanceName"`
	OSKey             string         `json:"osKey"`
	OSLabel           string         `json:"osLabel"`
	ImageID           string         `json:"imageId"`
	LoginUser         string         `json:"loginUser"`
	LoginPort         int            `json:"loginPort"`
	ClientCIDR        string         `json:"clientCidrIp"`
	InternetBandwidth int            `json:"internetMaxBandwidthOut"`
	PublicIPMode      string         `json:"publicIpMode"`
	PublicIPModeLabel string         `json:"publicIpModeLabel"`
	SystemDisk        map[string]any `json:"systemDisk"`
	Network           map[string]any `json:"network"`
	Pricing           map[string]any `json:"pricing"`
	Warnings          []string       `json:"warnings"`
}
