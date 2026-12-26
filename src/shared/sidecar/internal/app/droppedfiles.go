package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"panelyth/sidecar/internal/fsx"
	"panelyth/sidecar/internal/index"
	"panelyth/sidecar/internal/media"
	"panelyth/sidecar/internal/pathkey"
	"panelyth/sidecar/internal/query"
	"panelyth/sidecar/internal/rpc"
)

// Files dropped from other apps (ADR-0049). The preload reads the paths from
// the dropped File objects, which a page cannot make up. Here they become
// index entries and a selection, so the copy dialogs, the job queue and
// uploads take them as they take any other selection.

const (
	// MaxDropPaths is the most items one drop may carry (as selection.paths).
	MaxDropPaths = 10_000
	// dropChunk bounds one index transaction, so a drop never holds the
	// writer for long.
	dropChunk = 1000
)

type (
	dragTakeParams struct {
		Paths []string `json:"paths"`
	}
	dropFolder struct {
		DirID int64  `json:"dirId"`
		Path  string `json:"path"`
	}
	dragTakeResult struct {
		Selection selectionWire `json:"selection"`
		Count     int           `json:"count"`
		// Missing counts the items that could not be read.
		Missing int `json:"missing"`
		// Folder holds every item, or is nil when they come from several: a
		// drop on it would copy the items onto themselves.
		Folder *dropFolder `json:"folder"`
	}
)

// droppedSource is the session of one drop: its entries in the order given.
type droppedSource struct {
	store *index.Store
	ids   []int64
}

func (d *droppedSource) IDs(context.Context, index.Descriptor) ([]int64, error) { return d.ids, nil }

func (d *droppedSource) Names(ctx context.Context) (map[int64]index.NameRow, error) {
	items, err := d.store.LoadItems(ctx, d.ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]index.NameRow, len(items))
	for _, it := range items {
		out[it.ID] = index.NameRow{Name: index.FoldName(it.Name), IsDir: it.Kind == media.KindDir}
	}
	return out, nil
}

// Missing: an entry deleted meanwhile fails in the job, which says so.
func (d *droppedSource) Missing() {}

// foundAt describes one path as it is on disk; links are not followed.
func foundAt(clean string) (index.Found, error) {
	fi, err := os.Lstat(clean)
	if err != nil {
		return index.Found{}, err
	}
	name := filepath.Base(clean)
	link := fsx.IsLink(fs.FileInfoToDirEntry(fi))
	if !link {
		// The platform's stat also has the birth time (Linux).
		if fi, err = fsx.Stat(clean); err != nil {
			return index.Found{}, err
		}
	}
	f := index.Found{Dir: filepath.Dir(clean), Name: name, Kind: media.KindDir, MtimeNs: fi.ModTime().UnixNano(),
		BtimeNs: fsx.FileTimes(fi).BirthNs, Attrs: fsx.AttrsOf(name, fi)}
	switch {
	case link:
		f.Kind, f.Ext = media.KindLink, media.Ext(name)
	case !fi.IsDir():
		var ok bool
		if f.Kind, f.Ext, ok = media.ClassifyFile(name, fi.Size()); !ok {
			f.Kind = media.KindFile
		}
	}
	if f.Kind != media.KindDir {
		f.Size = fi.Size()
	}
	return f, nil
}

func (s *indexService) dragTake(ctx context.Context, p dragTakeParams) (dragTakeResult, error) {
	if len(p.Paths) > MaxDropPaths {
		return dragTakeResult{}, rpc.NewError(rpc.CodeInvalidArgument, "too many items were dropped at once")
	}
	res := dragTakeResult{}
	ids := make([]int64, 0, len(p.Paths))
	seen := make(map[int64]bool, len(p.Paths))
	dirs := index.FoundDirs{}
	gen := s.store.NextGeneration()
	for chunk := range slices.Chunk(p.Paths, dropChunk) {
		found := make([]index.Found, 0, len(chunk))
		for _, path := range chunk {
			if err := ctx.Err(); err != nil {
				return dragTakeResult{}, rpc.NewError(rpc.CodeCancelled, "cancelled")
			}
			clean, err := pathkey.Clean(path)
			if err != nil {
				return dragTakeResult{}, rpc.NewError(rpc.CodeInvalidPath, "dropped items need absolute paths")
			}
			f, err := foundAt(clean)
			if err != nil || f.Dir == clean { // gone, unreadable, or a whole drive
				res.Missing++
				continue
			}
			found = append(found, f)
		}
		got, err := s.store.PutFound(ctx, gen, found, dirs)
		if err != nil {
			return dragTakeResult{}, dbError(err)
		}
		for _, id := range got {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return dragTakeResult{}, rpc.NewError(rpc.CodeNotFound, "none of the dropped items could be read")
	}
	snap, err := s.queries.OpenSource(ctx, query.OwnerDrop, index.Descriptor{Scope: index.ScopeAll, ShowHidden: true},
		&droppedSource{store: s.store, ids: ids})
	if err != nil {
		return dragTakeResult{}, dbError(err)
	}
	res.Count = len(ids)
	res.Selection = selectionWire{QueryID: snap.QueryID, Version: snap.Version,
		Ranges: [][2]int{{0, len(ids)}}, Include: []int64{}, Exclude: []int64{}}
	res.Folder, err = s.commonFolder(ctx, ids)
	return res, err
}

// commonFolder is the one folder that holds every entry, or nil.
func (s *indexService) commonFolder(ctx context.Context, ids []int64) (*dropFolder, error) {
	parents, err := s.store.ParentDirs(ctx, ids)
	if err != nil {
		return nil, dbError(err)
	}
	if len(parents) != 1 {
		return nil, nil
	}
	for id := range parents {
		dir, err := s.store.Dir(ctx, id)
		if errors.Is(err, index.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, dbError(err)
		}
		return &dropFolder{DirID: dir.ID, Path: dir.Path}, nil
	}
	return nil, nil
}
