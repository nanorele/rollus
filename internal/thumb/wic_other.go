//go:build !windows

package thumb

import "image"

// decodeScaledNative is a no-op off Windows; the pure-Go decoder is used.
func decodeScaledNative([]byte, int) (*image.RGBA, bool) { return nil, false }
