package spawnrules

// Level is a channel A method's permission level (§5.3).
type Level string

const (
	Auto     Level = "auto"
	Confirm  Level = "confirm"
	Input    Level = "input"
	Disabled Level = "disabled"
)

// DefaultLevel is the method level for agent.spawn when the user set no override.
const DefaultLevel = Confirm

// EffectiveLevel applies the method setting, preset levels and mandatory floors to a batch.
func EffectiveLevel(rows []SpawnRow, routeValid bool, setting Level) Level {
	if setting == "" {
		setting = DefaultLevel
	}
	if setting != Auto && setting != Confirm {
		return Disabled
	}
	result := Auto
	if len(rows) == 0 {
		return Confirm
	}
	for _, row := range rows {
		level := row.Level
		if level == "" {
			level = setting
		}
		if level == Disabled || level != Auto && level != Confirm {
			return Disabled
		}
		if level == Confirm || (!row.SameRepo && !row.Allowed) || row.RecentInput || !routeValid {
			result = Confirm
		}
	}
	return result
}
