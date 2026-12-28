package codec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

func init() {
	for name, c := range map[string]Codec{"application/json": jsonCodec{}, "text/plain": textCodec{}} {
		if err := Register(name, c); err != nil {
			panic(err)
		}
	}
}

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }

func (jsonCodec) Unmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

type textCodec struct{}

func (textCodec) Marshal(v any) ([]byte, error) {
	switch value := v.(type) {
	case string:
		if utf8.ValidString(value) {
			return []byte(value), nil
		}
	case []byte:
		if utf8.Valid(value) {
			return bytes.Clone(value), nil
		}
	default:
		return nil, fmt.Errorf("text cannot encode %T", v)
	}
	return nil, errors.New("text is not valid UTF-8")
}

func (textCodec) Unmarshal(data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("text is not valid UTF-8")
	}
	switch target := v.(type) {
	case *string:
		*target = string(data)
	case *[]byte:
		*target = bytes.Clone(data)
	case *any:
		*target = string(data)
	default:
		return fmt.Errorf("text cannot decode into %T", v)
	}
	return nil
}
