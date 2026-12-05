package queue

import (
	"bufio"
	"io"
	"os"
)

func ioPipe() (*os.File, *os.File) {
	r, w, err := os.Pipe()
	if err != nil {
		panic(err)
	}
	return r, w
}

func scanLines(r io.Reader, emit func(string)) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64*1024), 1024*1024)
	for s.Scan() {
		emit(s.Text())
	}
}
