package app

import "strings"

func Mainland(region string) bool {
	r := strings.ToLower(strings.TrimSpace(region))
	return strings.HasPrefix(r, "cn-") && r != "cn-hongkong"
}
func PoolKey(ak, region string) string {
	if strings.TrimSpace(ak) == "" {
		return ""
	}
	if Mainland(region) {
		return strings.TrimSpace(ak) + "|mainland"
	}
	return strings.TrimSpace(ak) + "|overseas"
}
func (g AccountGroup) PoolID() string {
	if name := strings.TrimSpace(g.PoolAlias); name != "" {
		return PoolKey("shared:"+name, g.RegionID)
	}
	if g.Owner != "" {
		return PoolKey("owner:"+g.Owner, g.RegionID)
	}
	return PoolKey(g.AccessKeyID, g.RegionID)
}
func DefaultLimit(region string) float64 {
	if Mainland(region) {
		return 20
	}
	return 200
}
