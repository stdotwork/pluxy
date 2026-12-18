//go:build !darwin

package cpa

func systemTable() processTable { return nil }
