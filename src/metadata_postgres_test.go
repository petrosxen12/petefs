package main

// Tests for classifyMetadataErr, metadataErrorClass, buildNodes, wireTree, and
// syncInodeCounterFromInt64Map have been removed: those functions are now
// internal to src/src/internal/metadata and are tested there.
//
// Tree-construction logic (wireNodeTree, syncInodeCounter, buildNodeTree) is
// covered by tree_test.go which uses the public metadata.RawNode API.
