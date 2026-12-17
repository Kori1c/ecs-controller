package worker

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ValidateCron validates a standard 5-field cron expression:
// minute (0-59), hour (0-23), day-of-month (1-31), month (1-12), day-of-week (0-7, 0/7=Sun).
func ValidateCron(expr string) error {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return fmt.Errorf("Cron 表达式不能为空")
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return fmt.Errorf("Cron 表达式必须包含 5 个字段（分 时 日 月 周）")
	}
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for i, field := range fields {
		if _, err := parseCronField(field, bounds[i][0], bounds[i][1], i == 4); err != nil {
			return fmt.Errorf("Cron 第 %d 字段 %q 无效: %w", i+1, field, err)
		}
	}
	return nil
}

func CronMatches(expr string, t time.Time) bool {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return false
	}
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	vals := []int{t.Minute(), t.Hour(), t.Day(), int(t.Month()), int(t.Weekday())}
	for i, field := range fields {
		matched, err := parseCronField(field, bounds[i][0], bounds[i][1], i == 4)
		if err != nil || !matched[vals[i]] {
			return false
		}
	}
	return true
}

// CronTriggeredInWindow returns true if expr matched any minute in
// [now - windowMinutes, now] (inclusive), along with the latest matching slot key.
func CronTriggeredInWindow(expr string, now time.Time, windowMinutes int) (bool, string) {
	if strings.TrimSpace(expr) == "" || ValidateCron(expr) != nil {
		return false, ""
	}
	if windowMinutes < 1 {
		windowMinutes = 15
	}
	base := now.Truncate(time.Minute)
	for offset := 0; offset <= windowMinutes; offset++ {
		candidate := base.Add(-time.Duration(offset) * time.Minute)
		if CronMatches(expr, candidate) {
			return true, candidate.Format("2006-01-02T15:04")
		}
	}
	return false, ""
}

func parseCronField(field string, minVal, maxVal int, isDOW bool) (map[int]bool, error) {
	out := make(map[int]bool)
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("存在空分段")
		}
		step := 1
		rangePart := part
		if idx := strings.IndexByte(part, '/'); idx >= 0 {
			rangePart = part[:idx]
			parsedStep, err := strconv.Atoi(part[idx+1:])
			if err != nil || parsedStep <= 0 {
				return nil, fmt.Errorf("步长无效")
			}
			step = parsedStep
		}
		start, end := minVal, maxVal
		if rangePart == "*" || rangePart == "" {
			// full range
		} else if idx := strings.IndexByte(rangePart, '-'); idx >= 0 {
			a, err1 := strconv.Atoi(rangePart[:idx])
			b, err2 := strconv.Atoi(rangePart[idx+1:])
			if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
				return nil, fmt.Errorf("范围超出 [%d,%d]", minVal, maxVal)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil || v < minVal || v > maxVal {
				return nil, fmt.Errorf("数值超出 [%d,%d]", minVal, maxVal)
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
			} else {
				end = v
			}
		}
		for v := start; v <= end; v += step {
			val := v
			if isDOW && val == 7 {
				val = 0
			}
			out[val] = true
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未匹配任何值")
	}
	return out, nil
}

func weekdayAllowed(weekdays string, wd time.Weekday) bool {
	weekdays = strings.TrimSpace(weekdays)
	if weekdays == "" {
		return true
	}
	target := strconv.Itoa(int(wd))
	for _, part := range strings.Split(weekdays, ",") {
		p := strings.TrimSpace(part)
		if p == target || (wd == time.Sunday && p == "7") {
			return true
		}
	}
	return false
}
