package codec

import "fmt"

// Transcode reads data as one media type and writes it as another.
func Transcode(from, to string, data []byte) ([]byte, error) {
	source, err := Lookup(from)
	if err != nil {
		return nil, err
	}
	target, err := Lookup(to)
	if err != nil {
		return nil, err
	}
	var value any
	if err := source.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("decode %s: %w", from, err)
	}
	out, err := target.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", to, err)
	}
	return out, nil
}
