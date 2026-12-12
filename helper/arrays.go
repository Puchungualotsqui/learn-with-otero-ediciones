package helper

import (
	"slices"
)

// Contains returns true if elem is in slice.
func Contains[T comparable](slice []T, elem T) bool {
	return slices.Contains(slice, elem)
}

func Remove[T comparable](slice []T, id T) []T {
	result := make([]T, 0, len(slice))
	for _, v := range slice {
		if v != id {
			result = append(result, v)
		}
	}
	return result
}
