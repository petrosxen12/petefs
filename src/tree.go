package main

import (
	"fmt"
	"os"
	"sync/atomic"

	"github.com/petrosxen12/petefs/src/internal/metadata"
)

// buildNodeTree constructs the in-memory filesystem tree from the flat []RawNode
// slice returned by MetadataStore.LoadTree. It loads file content from storage,
// wires parent→child relationships, and advances the global inode counter.
func buildNodeTree(raws []metadata.RawNode, rootID uint64, f *FS) (*Node, error) {
	nodes := make(map[uint64]*Node, len(raws))

	for _, r := range raws {
		node := &Node{
			ID:      r.InodeID,
			fs:      f,
			Name:    r.Name,
			Mode:    r.Mode,
			Size:    r.Size,
			ModTime: r.ModifiedAt,
		}
		if r.IsDir {
			node.Children = make(map[string]*Node)
		} else {
			node.Content = []byte{}
			if f != nil && f.storage != nil {
				content, err := f.storage.Read(node.ID)
				if err == nil {
					node.Content = content
					node.Size = uint64(len(content))
				} else if !os.IsNotExist(err) {
					return nil, fmt.Errorf("load blob for inode %d: %w", node.ID, err)
				}
			}
		}
		nodes[r.InodeID] = node
	}

	if err := wireNodeTree(nodes, raws); err != nil {
		return nil, err
	}

	root := nodes[rootID]
	if root == nil {
		return nil, fmt.Errorf("root inode %d not found", rootID)
	}
	root.Name = "/"
	root.Parent = nil

	syncInodeCounter(nodes, rootID)
	return root, nil
}

// wireNodeTree connects parent→child relationships using the ParentID field
// in each RawNode. Nodes with ParentID == 0 are treated as the root (no parent).
func wireNodeTree(nodes map[uint64]*Node, raws []metadata.RawNode) error {
	for _, r := range raws {
		if r.ParentID == 0 {
			continue
		}
		parent := nodes[r.ParentID]
		child := nodes[r.InodeID]
		if parent == nil || child == nil {
			return fmt.Errorf("invalid metadata graph edge parent=%d child=%d", r.ParentID, r.InodeID)
		}
		if parent.Children == nil {
			return fmt.Errorf("parent inode %d is not a directory", r.ParentID)
		}
		child.Parent = parent
		parent.Children[r.Name] = child
	}
	return nil
}

// syncInodeCounter advances the global atomic inode counter past the highest
// restored ID so that memory-mode paths calling nextInode() don't collide.
func syncInodeCounter(nodes map[uint64]*Node, rootID uint64) {
	maxID := rootID
	for id := range nodes {
		if id > maxID {
			maxID = id
		}
	}
	for {
		current := atomic.LoadUint64(&inodeCounter)
		if current >= maxID {
			break
		}
		if atomic.CompareAndSwapUint64(&inodeCounter, current, maxID) {
			break
		}
	}
}
