package host

import (
	"fmt"
	"os"
)

const (
	asideAfter = 16 << 20
	partOfMany = 4 << 20
)

type laid struct {
	folder string
	file   *os.File
	places map[string]laidPlace
	end    int64
}

type laidPlace struct {
	at         int64
	size, room int
}

func (l *laid) Put(id string, whole []byte) error {
	if l.file == nil {
		file, err := os.CreateTemp(l.folder, "laid-*")
		if err != nil {
			return err
		}
		if err := os.Remove(file.Name()); err != nil {
			file.Close()
			return err
		}
		l.file, l.places, l.end = file, map[string]laidPlace{}, 0
	}
	p := l.places[id]
	if len(whole) > p.room {
		p.at, p.room = l.end, 2*len(whole)
		l.end += int64(p.room)
	}
	p.size = len(whole)
	if _, err := l.file.WriteAt(whole, p.at); err != nil {
		return err
	}
	l.places[id] = p
	return nil
}

func (l *laid) Item(id string) ([]byte, error) {
	p, ok := l.places[id]
	if !ok {
		return nil, fmt.Errorf("%s was not put aside", id)
	}
	whole := make([]byte, p.size)
	_, err := l.file.ReadAt(whole, p.at)
	return whole, err
}

func (l *laid) close() {
	if l.file != nil {
		l.file.Close()
	}
	l.file, l.places = nil, nil
}
