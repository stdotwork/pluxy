package main

import (
	"context"
	"slices"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const vertexFilePackageID = "test/vertex-file"

func loginFileFor(id string) ([]protocol.LoginMethod, sdk.LoginFileHandler) {
	if id != vertexFilePackageID {
		return loginMethods, nil
	}
	methods := append(slices.Clone(loginMethods), protocol.LoginMethod{Method: "vertex_file", Kind: protocol.LoginAPIKey, Label: "Test Vertex file",
		Inputs: []protocol.LoginInput{{Name: "vertex_file", Label: "Key file", Secret: true}},
		File:   &protocol.LoginFile{Import: "vertex", Input: "vertex_file"}})
	return methods, func(context.Context, sdk.LoginFileCall) (*protocol.FileAccount, error) {
		return &protocol.FileAccount{ID: "test-vertex-file"}, nil
	}
}
