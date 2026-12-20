package app

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseWarningLevels validates up to 5 ascending integer percentages strictly
// within (0, threshold).
func ParseWarningLevels(raw string, threshold float64) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	normalized := strings.ReplaceAll(raw, "，", ",")
	var levels []int
	prev := 0
	for _, item := range strings.Split(normalized, ",") {
		part := strings.TrimSpace(item)
		if part == "" {
			continue
		}
		val, err := strconv.Atoi(part)
		if err != nil || val <= prev || float64(val) >= threshold || len(levels) >= 5 {
			return nil, fmt.Errorf("多级预警阈值须为最多 5 个升序整数，大于 0 且小于保护阈值")
		}
		levels = append(levels, val)
		prev = val
	}
	return levels, nil
}

func ParseWindowClockMinutes(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "24:00" {
		return 24 * 60, nil
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("时间格式须为 HH:MM，例如 08:00 或 24:00")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("无效的时间: %s", raw)
	}
	return h*60 + m, nil
}

func ParseMonthDays(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	normalized := strings.ReplaceAll(raw, "，", ",")
	seen := map[int]bool{}
	var days []int
	for _, token := range strings.Split(normalized, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if strings.Contains(token, "-") {
			bounds := strings.SplitN(token, "-", 2)
			start, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil || start < 1 || end > 31 || start > end {
				return nil, fmt.Errorf("日期范围无效: %s（支持 1-31）", token)
			}
			for d := start; d <= end; d++ {
				if !seen[d] {
					seen[d] = true
					days = append(days, d)
				}
			}
			continue
		}
		day, err := strconv.Atoi(token)
		if err != nil || day < 1 || day > 31 {
			return nil, fmt.Errorf("日期无效: %s（支持 1-31）", token)
		}
		if !seen[day] {
			seen[day] = true
			days = append(days, day)
		}
	}
	return days, nil
}

func ValidateRunWindow(dailyStart, dailyEnd, monthDays string) error {
	if _, err := ParseMonthDays(monthDays); err != nil {
		return err
	}
	ds := strings.TrimSpace(dailyStart)
	de := strings.TrimSpace(dailyEnd)
	if ds == "" && de == "" {
		return nil
	}
	if ds == "" || de == "" {
		return fmt.Errorf("每日开始和结束时间须同时填写，或同时留空")
	}
	sMin, err := ParseWindowClockMinutes(ds)
	if err != nil {
		return err
	}
	eMin, err := ParseWindowClockMinutes(de)
	if err != nil {
		return err
	}
	if sMin == eMin {
		return fmt.Errorf("开始时间和结束时间不能相同")
	}
	return nil
}
