package app

import "time"

type AccountGroup struct {
	GroupKey                 string  `json:"groupKey"`
	AccessKeyID              string  `json:"AccessKeyId"`
	AccessKeySecret          string  `json:"AccessKeySecret"`
	RegionID                 string  `json:"regionId"`
	SiteType                 string  `json:"siteType"`
	MaxTraffic               float64 `json:"maxTraffic"`
	Remark                   string  `json:"remark"`
	ScheduleEnabled          bool    `json:"scheduleEnabled"`
	ScheduleStartEnabled     bool    `json:"scheduleStartEnabled"`
	ScheduleStopEnabled      bool    `json:"scheduleStopEnabled"`
	StartTime                string  `json:"startTime"`
	StopTime                 string  `json:"stopTime"`
	ScheduleBlockedByTraffic bool    `json:"scheduleBlockedByTraffic"`
}

type Account struct {
	ID                       int64
	AccessKeyID              string
	AccessKeySecret          string
	RegionID                 string
	InstanceID               string
	MaxTraffic               float64
	ScheduleEnabled          bool
	ScheduleStartEnabled     bool
	ScheduleStopEnabled      bool
	StartTime                string
	StopTime                 string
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
	InternetBandwidth        int
	PublicIP                 string
	PublicIPMode             string
	EIPAllocationID          string
	EIPAddress               string
	EIPManaged               bool
	PrivateIP                string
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
	LastSeenAt               int64
	MissingCount             int
	MissingSince             int64
	CloudPresence            string
	IsDeleted                int
	WindowEnabled            bool
	WindowDailyStart         string
	WindowDailyEnd           string
	WindowMonthDays          string
	SoftFuseState            string
	SoftFusePayload          string
}

type EIPProfile struct {
	AllocationID       string `json:"allocationId"`
	IPAddress          string `json:"ipAddress"`
	RegionID           string `json:"regionId"`
	ISP                string `json:"isp"`
	Netmode            string `json:"netmode"`
	InternetChargeType string `json:"internetChargeType"`
	InstanceChargeType string `json:"instanceChargeType"`
	Bandwidth          int    `json:"bandwidth"`
	ResourceGroupID    string `json:"resourceGroupId"`
	Name               string `json:"name"`
	BandwidthPackageID string `json:"bandwidthPackageId"`
	DeletionProtection bool   `json:"deletionProtection"`
}

type EIPSwap struct {
	ID                 int64  `json:"id"`
	AccountID          int64  `json:"accountId"`
	InstanceID         string `json:"instanceId"`
	RegionID           string `json:"regionId"`
	OldAllocationID    string `json:"oldAllocationId"`
	OldIP              string `json:"oldIp"`
	NewAllocationID    string `json:"newAllocationId"`
	NewIP              string `json:"newIp"`
	BandwidthPackageID string `json:"bandwidthPackageId"`
	ProfileJSON        string `json:"profileJson,omitempty"`
	Status             string `json:"status"`
	CreatedAt          int64  `json:"createdAt"`
	UpdatedAt          int64  `json:"updatedAt"`
}

type DNSBinding struct {
	ID           int64  `json:"id"`
	AccountID    int64  `json:"accountId"`
	Hostname     string `json:"hostname"`
	RecordType   string `json:"recordType"`
	Proxied      bool   `json:"proxied"`
	Enabled      bool   `json:"enabled"`
	LastIP       string `json:"lastIp"`
	LastSyncedAt int64  `json:"lastSyncedAt"`
	LastError    string `json:"lastError"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type APIKey struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	KeyPrefix  string `json:"keyPrefix"`
	Scope      string `json:"scope"`
	LastUsedAt int64  `json:"lastUsedAt"`
	CreatedAt  int64  `json:"createdAt"`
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
