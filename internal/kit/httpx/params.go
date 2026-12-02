package httpx

import (
	"errors"
	"strconv"
)

func ParseSeqParam(v, name string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New(name + " noto'g'ri")
	}
	return n, nil
}
