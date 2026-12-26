package buffer

const MaxBytes = 4 << 20
const MaxRecords = 500
const prefix = `{"records":[`
const envelope = len(prefix) + 2

// Batch holds complete encoded events, including room for the JSON envelope.
type Batch struct {
	records [][]byte
	size    int
}

func Fits(raw []byte) bool { return len(raw)+envelope <= MaxBytes }

func (b *Batch) Full() bool { return len(b.records) >= MaxRecords }

func (b *Batch) Empty() bool { return len(b.records) == 0 }

func (b *Batch) CanAdd(raw []byte) bool {
	return !b.Full() && envelope+b.size+len(b.records)+len(raw) <= MaxBytes
}

func (b *Batch) Add(raw []byte) {
	b.records = append(b.records, raw)
	b.size += len(raw)
}

func (b *Batch) Drain() ([]byte, int) {
	n := len(b.records)
	if n == 0 {
		return nil, 0
	}
	body := make([]byte, 0, envelope+b.size+n-1)
	body = append(body, prefix...)
	for i, raw := range b.records {
		if i > 0 {
			body = append(body, ',')
		}
		body = append(body, raw...)
	}
	*b = Batch{}
	return append(body, ']', '}'), n
}
