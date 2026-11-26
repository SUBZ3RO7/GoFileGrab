package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type dedupMode string

const (
	dedupAll            dedupMode = "all"
	dedupName           dedupMode = "name"
	publicationLockName           = ".gofilegrab-publication.lock"
)

func (o options) dedupMode() dedupMode {
	if o.dedup == "name" || (o.dedup == "auto" && o.preserveNames()) {
		return dedupName
	}
	return dedupAll
}

// nameExtension returns the extension that numbering keeps at the end.
// Dotfiles such as .config have none, so they become .config-1. A dotted
// hostname prefix is not an extension either: in example.com-download the
// ".com-download" part contains a dash, so the name counts as extensionless.
func nameExtension(name string) string {
	extension := filepath.Ext(name)
	if extension == name || strings.Contains(extension, "-") {
		return ""
	}
	return extension
}

// familyNumber recognizes only names this basename's numbering can generate.
// This is also used when duplicate detection is scoped to a name family.
func familyNumber(base, name string) (int, bool) {
	if base == name {
		return 0, true
	}
	extension := nameExtension(base)
	prefix := strings.TrimSuffix(base, extension) + "-"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, extension) {
		return 0, false
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(name, prefix), extension)
	number, err := strconv.Atoi(digits)
	return number, err == nil && number > 0 && strconv.Itoa(number) == digits
}

func selectDestination(root *os.Root, base string, size int64, digest []byte, blocked map[int]bool, mode dedupMode) (string, bool, error) {
	if mode == dedupName && len(blocked) == 0 {
		// A distinct URL normally has a distinct preferred name. Avoid reading
		// the whole directory until that name is actually occupied.
		if _, err := root.Lstat(base); errors.Is(err, os.ErrNotExist) {
			return base, false, nil
		} else if err != nil {
			return "", false, errors.New("cannot inspect destination filename")
		}
	}
	directory, err := root.Open(".")
	if err != nil {
		return "", false, errors.New("cannot inspect destination directory")
	}
	defer directory.Close()
	type candidate struct {
		name   string
		number int
		family bool
	}
	var candidates []candidate
	occupied := make(map[int]bool)
	for number := range blocked {
		occupied[number] = true
	}
	for {
		entries, err := directory.ReadDir(256)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, errors.New("cannot inspect destination directory")
		}
		for _, entry := range entries {
			// Incomplete downloads must never be treated as saved content,
			// including our own completed temporary file awaiting publication.
			if entry.Name() == publicationLockName || (strings.HasPrefix(entry.Name(), ".gofilegrab-") && strings.HasSuffix(entry.Name(), ".part")) {
				continue
			}
			number, ok := familyNumber(base, entry.Name())
			if !ok {
				// On case-insensitive filesystems, Main.js can occupy main.js.
				// Confirm that both spellings resolve to the same entry; Linux
				// filesystems that distinguish case keep separate name families.
				number, ok = familyNumber(strings.ToLower(base), strings.ToLower(entry.Name()))
				if ok {
					canonical, nameErr := numberedPath(base, number)
					if nameErr != nil {
						return "", false, nameErr
					}
					expected, expectedErr := root.Lstat(canonical)
					actual, actualErr := root.Lstat(entry.Name())
					ok = expectedErr == nil && actualErr == nil && os.SameFile(expected, actual)
				}
			}
			if ok {
				occupied[number] = true
			}
			if mode == dedupAll || ok {
				candidates = append(candidates, candidate{entry.Name(), number, ok})
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	// Prefer a matching original/numbered name when several copies already
	// exist. Otherwise choose a deterministic name across the output directory.
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].family != candidates[j].family {
			return candidates[i].family
		}
		if candidates[i].family && candidates[i].number != candidates[j].number {
			return candidates[i].number < candidates[j].number
		}
		return candidates[i].name < candidates[j].name
	})
	for _, candidate := range candidates {
		identical, err := identicalFile(root, candidate.name, size, digest)
		if err != nil {
			return "", false, err
		}
		if identical {
			return candidate.name, true, nil
		}
	}
	for number := 0; ; number++ {
		if !occupied[number] {
			name, err := numberedPath(base, number)
			return name, false, err
		}
	}
}

func identicalFile(root *os.Root, name string, size int64, digest []byte) (bool, error) {
	before, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errors.New("cannot inspect existing file for duplicate detection")
	}
	// Never follow symlinks or read directories, pipes, sockets, or devices.
	if !before.Mode().IsRegular() || before.Size() != size {
		return false, nil
	}
	file, err := root.OpenFile(name, comparisonOpenFlags(), 0)
	if err != nil {
		// A replaced entry may now be a symlink or non-regular file.
		current, statErr := root.Lstat(name)
		if errors.Is(statErr, os.ErrNotExist) || (statErr == nil && (!current.Mode().IsRegular() || !os.SameFile(before, current))) {
			return false, nil
		}
		return false, errors.New("cannot read existing file for duplicate detection")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return false, errors.New("cannot inspect existing file for duplicate detection")
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) || opened.Size() != size {
		return false, nil
	}
	hash := sha256.New()
	// A concurrently growing file must not turn hashing into an unbounded read.
	n, err := io.Copy(hash, io.LimitReader(file, size+1))
	if err != nil {
		return false, errors.New("cannot compare existing file contents")
	}
	after, err := file.Stat()
	if err != nil {
		return false, errors.New("cannot inspect existing file after comparison")
	}
	current, err := root.Lstat(name)
	if err != nil {
		return false, nil
	}
	if !current.Mode().IsRegular() || !os.SameFile(opened, current) || n != size || after.Size() != size || current.Size() != size || !opened.ModTime().Equal(after.ModTime()) || !after.ModTime().Equal(current.ModTime()) {
		return false, nil
	}
	return bytes.Equal(hash.Sum(nil), digest), nil
}
