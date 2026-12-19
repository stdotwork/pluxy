//go:build !unix

package cpa

func ownedBy(string, int) bool { return false }
