package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/fidraq/fidraq/khazina/internal/pkg/sharecard"
)

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(in io.Reader, out io.Writer) error {
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	var card sharecard.Card
	if err := dec.Decode(&card); err != nil {
		return fmt.Errorf("read the share card as JSON on standard input: %w", err)
	}
	if dec.More() {
		return errors.New("standard input holds more than one share card: send one JSON object per run")
	}
	png, err := sharecard.Render(card)
	if err != nil {
		return err
	}
	_, err = out.Write(png)
	return err
}
