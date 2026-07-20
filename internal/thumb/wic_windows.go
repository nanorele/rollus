//go:build windows

package thumb

// Scaled JPEG decoding via Windows Imaging Component (the engine Explorer uses
// for its own thumbnails). The JPEG codec implements IWICBitmapSourceTransform,
// which decodes directly at 1/2, 1/4 or 1/8 DCT scale: entropy decoding still
// runs, but dequantization, IDCT and chroma upsampling happen on a fraction of
// the coefficients in SIMD-optimized native code. For a 20+MP photo reduced to
// a thumbnail this is roughly an order of magnitude faster than a full pure-Go
// decode, and the decoded frame is a few MB instead of ~100.
//
// COM is used through raw vtable calls; every failure path returns ok=false so
// the caller falls back to the pure-Go decoder.

import (
	"image"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modole32                   = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx         = modole32.NewProc("CoInitializeEx")
	procCoCreateInstance       = modole32.NewProc("CoCreateInstance")
	modwindowscodecs           = windows.NewLazySystemDLL("windowscodecs.dll")
	procWICConvertBitmapSource = modwindowscodecs.NewProc("WICConvertBitmapSource")
)

const (
	coinitMultithreaded  = 0x0
	coinitDisableOLE1DDE = 0x4
	rpcEChangedMode      = 0x80010106
	clsctxInprocServer   = 0x1

	wicDecodeMetadataCacheOnDemand = 0
	wicBitmapTransformRotate0      = 0
	wicInterpolationModeFant       = 3
)

var (
	clsidWICImagingFactory       = windows.GUID{Data1: 0xcacaf262, Data2: 0x9370, Data3: 0x4615, Data4: [8]byte{0xa1, 0x3b, 0x9f, 0x55, 0x39, 0xda, 0x4c, 0x0a}}
	iidIWICImagingFactory        = windows.GUID{Data1: 0xec5ec8a9, Data2: 0xc395, Data3: 0x4314, Data4: [8]byte{0x9c, 0x77, 0x54, 0xd7, 0xa9, 0x35, 0xff, 0x70}}
	iidIWICBitmapSourceTransform = windows.GUID{Data1: 0x3b16811b, Data2: 0x6a43, Data3: 0x4ec9, Data4: [8]byte{0xb7, 0x13, 0x3d, 0x5a, 0x0c, 0x13, 0xb9, 0x40}}
	guidPixelFormat24bppBGR      = windows.GUID{Data1: 0x6fddc324, Data2: 0x4e03, Data3: 0x4bfe, Data4: [8]byte{0xb1, 0x85, 0x3d, 0x77, 0x76, 0x8d, 0xc9, 0x0c}}
	guidPixelFormat32bppPBGRA    = windows.GUID{Data1: 0x6fddc324, Data2: 0x4e03, Data3: 0x4bfe, Data4: [8]byte{0xb1, 0x85, 0x3d, 0x77, 0x76, 0x8d, 0xc9, 0x10}}
)

// Vtable method indices (after IUnknown's QueryInterface/AddRef/Release).
const (
	vtQueryInterface = 0
	vtRelease        = 2

	// IWICImagingFactory
	vtFactoryCreateDecoderFromStream = 4
	vtFactoryCreateBitmapScaler      = 11
	vtFactoryCreateStream            = 14

	// IWICStream (ISequentialStream + IStream + own methods)
	vtStreamInitializeFromMemory = 16

	// IWICBitmapDecoder
	vtDecoderGetFrame = 13

	// IWICBitmapFrameDecode (IWICBitmapSource)
	vtFrameGetSize = 3

	// IWICBitmapSource (generic: scaler / format-converted source)
	vtSourceCopyPixels = 7

	// IWICBitmapScaler
	vtScalerInitialize = 8

	// IWICBitmapSourceTransform
	vtTransformCopyPixels           = 3
	vtTransformGetClosestSize       = 4
	vtTransformDoesSupportTransform = 6
)

// vtfn returns the idx-th function pointer of a COM object's vtable.
func vtfn(obj unsafe.Pointer, idx int) uintptr {
	vt := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vt, idx*int(unsafe.Sizeof(uintptr(0)))))
}

func comRelease(obj unsafe.Pointer) {
	if obj != nil {
		_, _, _ = syscall.SyscallN(vtfn(obj, vtRelease), uintptr(obj))
	}
}

func hrOK(hr uintptr) bool { return int32(hr) >= 0 }

// decodeScaledNative decodes JPEG bytes into an RGBA frame whose short side
// is at least minSide when the source allows it, using WIC's native DCT
// scaling. Returns ok=false on any failure so the caller can fall back.
func decodeScaledNative(data []byte, minSide int) (*image.RGBA, bool) {
	if len(data) == 0 || minSide <= 0 {
		return nil, false
	}
	// COM must be initialized on the calling OS thread. The thread is locked
	// for the duration of the call, and the per-thread init is deliberately
	// never undone — worker threads simply stay in the MTA.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded|coinitDisableOLE1DDE); !hrOK(hr) && uint32(hr) != rpcEChangedMode {
		return nil, false
	}

	var factory unsafe.Pointer
	if hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidWICImagingFactory)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIWICImagingFactory)), uintptr(unsafe.Pointer(&factory))); !hrOK(hr) || factory == nil {
		return nil, false
	}
	defer comRelease(factory)

	var stream unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(vtfn(factory, vtFactoryCreateStream),
		uintptr(factory), uintptr(unsafe.Pointer(&stream))); !hrOK(hr) || stream == nil {
		return nil, false
	}
	defer comRelease(stream)
	// WIC reads from our buffer directly; data is kept alive until the end.
	if hr, _, _ := syscall.SyscallN(vtfn(stream, vtStreamInitializeFromMemory),
		uintptr(stream), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data))); !hrOK(hr) {
		return nil, false
	}

	var dec unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(vtfn(factory, vtFactoryCreateDecoderFromStream),
		uintptr(factory), uintptr(stream), 0, wicDecodeMetadataCacheOnDemand,
		uintptr(unsafe.Pointer(&dec))); !hrOK(hr) || dec == nil {
		return nil, false
	}
	defer comRelease(dec)

	var frame unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(vtfn(dec, vtDecoderGetFrame),
		uintptr(dec), 0, uintptr(unsafe.Pointer(&frame))); !hrOK(hr) || frame == nil {
		return nil, false
	}
	defer comRelease(frame)

	var w, h uint32
	if hr, _, _ := syscall.SyscallN(vtfn(frame, vtFrameGetSize),
		uintptr(frame), uintptr(unsafe.Pointer(&w)), uintptr(unsafe.Pointer(&h))); !hrOK(hr) || w == 0 || h == 0 {
		return nil, false
	}

	// Largest power-of-two reduction that keeps the short side >= minSide;
	// the JPEG codec natively supports 1/1, 1/2, 1/4 and 1/8.
	short := min(w, h)
	k := uint32(1)
	for k < 8 && short/(2*k) >= uint32(minSide) {
		k *= 2
	}

	// First choice: IWICBitmapSourceTransform, which for baseline JPEG decodes
	// directly at the reduced DCT scale, skipping most dequantization/IDCT and
	// upsampling work.
	if k > 1 {
		if img, ok := wicCopyViaTransform(frame, w, h, k, minSide); ok {
			runtime.KeepAlive(data)
			return img, true
		}
	}

	// Fallback: full native decode + Fant scaler + pixel-format conversion,
	// all inside WIC — Go still receives only the small frame. This covers
	// progressive JPEG (whose codec cannot scale during decode) and unusual
	// source pixel formats, and is still several times cheaper than pulling a
	// full-resolution frame through the pure-Go decoder.
	var dw, dh uint32
	if w <= h {
		dw = min(uint32(minSide), w)
		dh = max(h*dw/w, 1)
	} else {
		dh = min(uint32(minSide), h)
		dw = max(w*dh/h, 1)
	}
	img, ok := wicCopyViaScaler(factory, frame, dw, dh)
	runtime.KeepAlive(data)
	return img, ok
}

// wicCopyViaTransform copies a natively downscaled frame as 24bppBGR via
// IWICBitmapSourceTransform and converts it to RGBA.
func wicCopyViaTransform(frame unsafe.Pointer, w, h, k uint32, minSide int) (*image.RGBA, bool) {
	var tr unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(vtfn(frame, vtQueryInterface),
		uintptr(frame), uintptr(unsafe.Pointer(&iidIWICBitmapSourceTransform)),
		uintptr(unsafe.Pointer(&tr))); !hrOK(hr) || tr == nil {
		return nil, false
	}
	defer comRelease(tr)

	cw, ch := (w+k-1)/k, (h+k-1)/k
	if hr, _, _ := syscall.SyscallN(vtfn(tr, vtTransformGetClosestSize),
		uintptr(tr), uintptr(unsafe.Pointer(&cw)), uintptr(unsafe.Pointer(&ch))); !hrOK(hr) || cw == 0 || ch == 0 || cw > w || ch > h {
		return nil, false
	}
	// The codec may snap to a size it cannot honour usefully: the full size
	// (progressive JPEG does no native scaling — the scaler path is cheaper)
	// or something too small for a sharp thumbnail.
	if cw == w || min(cw, ch)*4 < uint32(minSide)*3 {
		return nil, false
	}

	var supported int32
	if hr, _, _ := syscall.SyscallN(vtfn(tr, vtTransformDoesSupportTransform),
		uintptr(tr), wicBitmapTransformRotate0, uintptr(unsafe.Pointer(&supported))); !hrOK(hr) || supported == 0 {
		return nil, false
	}

	stride := int(cw) * 3
	buf := make([]byte, stride*int(ch))
	if hr, _, _ := syscall.SyscallN(vtfn(tr, vtTransformCopyPixels),
		uintptr(tr), 0, uintptr(cw), uintptr(ch),
		uintptr(unsafe.Pointer(&guidPixelFormat24bppBGR)), wicBitmapTransformRotate0,
		uintptr(uint32(stride)), uintptr(uint32(len(buf))), uintptr(unsafe.Pointer(&buf[0]))); !hrOK(hr) {
		return nil, false
	}
	return bgrToRGBA(buf, int(cw), int(ch), stride), true
}

// wicCopyViaScaler scales the frame to dw×dh with WIC's Fant scaler, converts
// to premultiplied 32bppPBGRA natively (preserving alpha — this path also
// serves PNG/HEIC/…) and copies the small result out. Go's image.RGBA is
// premultiplied too, so the conversion is a plain R/B swap.
func wicCopyViaScaler(factory, frame unsafe.Pointer, dw, dh uint32) (*image.RGBA, bool) {
	var scaler unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(vtfn(factory, vtFactoryCreateBitmapScaler),
		uintptr(factory), uintptr(unsafe.Pointer(&scaler))); !hrOK(hr) || scaler == nil {
		return nil, false
	}
	defer comRelease(scaler)
	if hr, _, _ := syscall.SyscallN(vtfn(scaler, vtScalerInitialize),
		uintptr(scaler), uintptr(frame), uintptr(dw), uintptr(dh), wicInterpolationModeFant); !hrOK(hr) {
		return nil, false
	}

	// WICConvertBitmapSource returns the source itself (AddRef'd) when the
	// format already matches, or a converting wrapper otherwise.
	var conv unsafe.Pointer
	if hr, _, _ := procWICConvertBitmapSource.Call(
		uintptr(unsafe.Pointer(&guidPixelFormat32bppPBGRA)), uintptr(scaler),
		uintptr(unsafe.Pointer(&conv))); !hrOK(hr) || conv == nil {
		return nil, false
	}
	defer comRelease(conv)

	stride := int(dw) * 4
	buf := make([]byte, stride*int(dh))
	if hr, _, _ := syscall.SyscallN(vtfn(conv, vtSourceCopyPixels),
		uintptr(conv), 0, uintptr(uint32(stride)), uintptr(uint32(len(buf))),
		uintptr(unsafe.Pointer(&buf[0]))); !hrOK(hr) {
		return nil, false
	}

	img := image.NewRGBA(image.Rect(0, 0, int(dw), int(dh)))
	for y := range int(dh) {
		s := buf[y*stride : y*stride+stride]
		d := img.Pix[y*img.Stride : y*img.Stride+int(dw)*4]
		for x := range int(dw) {
			d[x*4+0] = s[x*4+2]
			d[x*4+1] = s[x*4+1]
			d[x*4+2] = s[x*4+0]
			d[x*4+3] = s[x*4+3]
		}
	}
	return img, true
}

func bgrToRGBA(buf []byte, w, h, stride int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		s := buf[y*stride : y*stride+stride]
		d := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := range w {
			d[x*4+0] = s[x*3+2]
			d[x*4+1] = s[x*3+1]
			d[x*4+2] = s[x*3+0]
			d[x*4+3] = 0xFF
		}
	}
	return img
}
