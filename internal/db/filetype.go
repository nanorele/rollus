package db

import "strings"

// file_type categories, mirroring the original C++ classifier.
var (
	audioExt = set("mp3", "wav", "flac", "aac", "ogg", "wma", "m4a", "opus")
	imageExt = set("jpg", "jpeg", "jfif", "png", "gif", "bmp", "dib", "tif", "tiff",
		"svg", "webp", "ico", "heic", "heif", "hif", "avif", "jxl",
		// camera RAW formats (thumbnails come from their embedded JPEG previews)
		"cr2", "cr3", "crw", "nef", "nrw", "arw", "srf", "sr2", "dng", "orf",
		"rw2", "raf", "pef", "ptx", "srw", "x3f", "3fr", "fff", "erf", "kdc",
		"dcr", "k25", "mdc", "mos", "cap", "iiq", "mrw", "mef", "rwl", "gpr", "raw")
	videoExt = set("mp4", "avi", "mkv", "mov", "wmv", "flv", "webm", "mpeg", "mpg", "m4v")
	docExt   = set("pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "txt", "rtf", "odt", "ods", "odp", "csv")
	execExt  = set("exe", "msi", "bat", "cmd", "com", "scr", "ps1")
	archExt  = set("zip", "rar", "7z", "tar", "gz", "iso")
)

// AllFileTypes lists the categories used for filtering, in UI order.
var AllFileTypes = []string{"audio", "image", "document", "video", "executable", "archive", "system", "file"}

func set(items ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(items))
	for _, it := range items {
		m[it] = struct{}{}
	}
	return m
}

// DetermineFileType classifies a file by extension, falling back to a system
// check on the directory, then to the generic "file" category.
func DetermineFileType(extension, directory string) string {
	ext := strings.ToLower(strings.TrimPrefix(extension, "."))
	switch {
	case has(audioExt, ext):
		return "audio"
	case has(imageExt, ext):
		return "image"
	case has(videoExt, ext):
		return "video"
	case has(docExt, ext):
		return "document"
	case has(execExt, ext):
		return "executable"
	case has(archExt, ext):
		return "archive"
	}
	if isSystemDir(directory) {
		return "system"
	}
	return "file"
}

func has(m map[string]struct{}, k string) bool {
	_, ok := m[k]
	return ok
}

func isSystemDir(directory string) bool {
	d := strings.ToLower(directory)
	for _, marker := range []string{
		"windows", "program files", "programdata", "system32",
		"syswow64", "$recycle.bin", "system volume information",
	} {
		if strings.Contains(d, marker) {
			return true
		}
	}
	return false
}
