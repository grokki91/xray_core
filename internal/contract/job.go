package contract

// Job — данные схемы job: ход длительной операции панели (ADR-0049). Kind — diag или update;
// State — running, done, failed; Stage — этап, пока идёт; Started — время начала (секунды Unix);
// Result — итог по окончании: документ diag-report, update или error, как есть.
type Job struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	State   string    `json:"state"`
	Stage   string    `json:"stage"`
	Started int64     `json:"started"`
	Result  *Envelope `json:"result,omitempty"`
}

// Schema возвращает схему job.
func (Job) Schema() Schema { return Schema{Name: "job", Major: 1, Minor: 0} }
