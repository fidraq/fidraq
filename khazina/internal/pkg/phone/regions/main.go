package main

import (
	"fmt"

	"github.com/fidraq/fidraq/khazina/internal/pkg/phone"
)

func main() {
	for _, region := range phone.Regions() {
		fmt.Println(region)
	}
}
