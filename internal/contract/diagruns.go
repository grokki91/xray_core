package contract

// DiagRuns — данные схемы diag-runs: история отчётов диагностики от старого к новому; полный
// отчёт — документ diag-report по id.
type DiagRuns struct {
	Runs []DiagRun `json:"runs"`
}

// DiagRun — строка истории: id отчёта, вердикт прогона и число наблюдений по исходам.
type DiagRun struct {
	ID      string      `json:"id"`
	Health  string      `json:"health"`
	Summary DiagSummary `json:"summary"`
}

// Schema возвращает схему diag-runs.
func (DiagRuns) Schema() Schema { return Schema{Name: "diag-runs", Major: 1, Minor: 0} }
