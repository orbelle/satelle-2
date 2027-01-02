package factory

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

var StatOf = "/proc/%d/stat"

func above(pid int) (parent, group int, err error) {
	data, err := os.ReadFile(fmt.Sprintf(StatOf, pid))
	if err != nil {
		return 0, 0, err
	}
	said := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
	if len(said) < 3 {
		return 0, 0, errors.New("its stat is cut off")
	}
	parent, first := strconv.Atoi(said[1])
	group, second := strconv.Atoi(said[2])
	return parent, group, errors.Join(first, second)
}

func Ancestors(of int) (ids []int, err error) {
	for at := of; at > 1 && len(ids) < 1000; {
		parent, group, err := above(at)
		if err != nil && at == of {
			return nil, fmt.Errorf("process %d cannot be read: %w", of, err)
		}
		if err != nil {
			break
		}
		ids = append(ids, at, group)
		at = parent
	}
	return ids, nil
}
