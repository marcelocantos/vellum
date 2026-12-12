// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package rasterfit

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework Vision -framework ImageIO -framework CoreGraphics -framework CoreText

#import <Foundation/Foundation.h>
#import <Vision/Vision.h>
#import <ImageIO/ImageIO.h>
#import <CoreGraphics/CoreGraphics.h>
#import <CoreText/CoreText.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>

// vellum_ocr_line is one recognised run. height is in bitmap pixels of
// the oriented image; chars counts non-space characters.
typedef struct {
	float height;
	int chars;
} vellum_ocr_line;

// vellum_ocr is the outcome of one recognition. On failure err is a
// malloc'd string and lines is NULL. The caller frees both.
typedef struct {
	int width;
	int height;
	vellum_ocr_line *lines;
	int lineCount;
	char *err;
} vellum_ocr;

static char *vellum_strdup(NSString *s) {
	const char *utf = s.UTF8String;
	if (utf == NULL) {
		utf = "ocr failed";
	}
	return strdup(utf);
}

static bool vellum_oriented_size(CGImageSourceRef src, int maxEdge, int maxPixels, int *outW, int *outH) {
	CFDictionaryRef props = CGImageSourceCopyPropertiesAtIndex(src, 0, NULL);
	if (props == NULL) {
		return false;
	}
	NSNumber *nw = (__bridge NSNumber *)CFDictionaryGetValue(props, kCGImagePropertyPixelWidth);
	NSNumber *nh = (__bridge NSNumber *)CFDictionaryGetValue(props, kCGImagePropertyPixelHeight);
	NSNumber *no = (__bridge NSNumber *)CFDictionaryGetValue(props, kCGImagePropertyOrientation);
	long long w = nw.longLongValue, h = nh.longLongValue;
	int ori = no.intValue;
	CFRelease(props);
	if (w <= 0 || h <= 0 || w > maxEdge || h > maxEdge || w * h > maxPixels) {
		return false;
	}
	// 5–8 are transposed: the oriented height is the stored width.
	if (ori >= 5 && ori <= 8) {
		long long t = w;
		w = h;
		h = t;
	}
	*outW = w;
	*outH = h;
	return true;
}

static int vellum_line_chars(NSString *s) {
	int n = 0;
	for (NSUInteger i = 0; i < s.length; i++) {
		unichar c = [s characterAtIndex:i];
		if (c != ' ' && c != '\n' && c != '\t' && c != '\r') {
			n++;
		}
	}
	return n;
}

static vellum_ocr vellum_recognize(const void *bytes, int len, int maxEdge, int maxPixels) {
	vellum_ocr r = {0};
	@autoreleasepool {
		NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)len];
		CGImageSourceRef src = CGImageSourceCreateWithData((__bridge CFDataRef)data, NULL);
		if (src == NULL) {
			r.err = strdup("not an image");
			return r;
		}
		int w = 0, h = 0;
		bool sizeOK = vellum_oriented_size(src, maxEdge, maxPixels, &w, &h);
		CFRelease(src);
		if (!sizeOK) {
			r.err = strdup("invalid or oversized image dimensions");
			return r;
		}
		r.width = w;
		r.height = h;

		VNRecognizeTextRequest *req = [[VNRecognizeTextRequest alloc] init];
		req.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
		req.usesLanguageCorrection = YES;
		// The default drops anything under 1/32 of the image, which is
		// most of the text in a screenshot.
		req.minimumTextHeight = 0.001;
		VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithData:data options:@{}];
		NSError *error = nil;
		if (![handler performRequests:@[req] error:&error]) {
			r.err = vellum_strdup(error.localizedDescription ?: @"ocr failed");
			return r;
		}
		int n = 0;
		for (id obj in req.results) {
			if (![obj isKindOfClass:[VNRecognizedTextObservation class]]) continue;
			VNRecognizedText *best = [[(VNRecognizedTextObservation *)obj topCandidates:1] firstObject];
			if (best == nil || best.confidence < 0.5) continue;
			if (vellum_line_chars(best.string) <= 0) continue;
			n++;
		}
		if (n == 0) {
			return r;
		}
		if (n > 2000) n = 2000;
		vellum_ocr_line *lines = calloc((size_t)n, sizeof(vellum_ocr_line));
		if (lines == NULL) {
			r.err = strdup("out of memory");
			return r;
		}
		int i = 0;
		for (id obj in req.results) {
			if (i >= n) break;
			if (![obj isKindOfClass:[VNRecognizedTextObservation class]]) continue;
			VNRecognizedTextObservation *obs = obj;
			VNRecognizedText *best = [[obs topCandidates:1] firstObject];
			if (best == nil || best.confidence < 0.5) continue;
			int chars = vellum_line_chars(best.string);
			if (chars <= 0) continue;
			float height = (float)(obs.boundingBox.size.height * (CGFloat)h);
			if (!(height > 0)) continue;
			lines[i].height = height;
			lines[i].chars = chars;
			i++;
		}
		r.lines = lines;
		r.lineCount = i;
		return r;
	}
}

static int vellum_render_png(const char *text, double fontPx, int w, int h, void **out, int *outLen) {
	@autoreleasepool {
		if (text == NULL || w <= 0 || h <= 0 || !(fontPx > 0)) return -1;
		CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
		CGContextRef ctx = CGBitmapContextCreate(NULL, (size_t)w, (size_t)h, 8, (size_t)w * 4, cs, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
		CGColorSpaceRelease(cs);
		if (ctx == NULL) return -1;
		CGContextSetRGBFillColor(ctx, 1, 1, 1, 1);
		CGContextFillRect(ctx, CGRectMake(0, 0, w, h));
		CGContextSetTextMatrix(ctx, CGAffineTransformIdentity);

		NSString *str = [NSString stringWithUTF8String:text];
		CTFontRef font = CTFontCreateWithName(CFSTR("Helvetica-Bold"), fontPx, NULL);
		CGColorRef black = CGColorCreateGenericRGB(0, 0, 0, 1);
		NSDictionary *attrs = @{
			(__bridge id)kCTFontAttributeName: (__bridge id)font,
			(__bridge id)kCTForegroundColorAttributeName: (__bridge id)black,
		};
		NSAttributedString *as = [[NSAttributedString alloc] initWithString:str ?: @"" attributes:attrs];
		CTLineRef line = CTLineCreateWithAttributedString((__bridge CFAttributedStringRef)as);
		CGFloat ascent = 0, descent = 0, leading = 0;
		CTLineGetTypographicBounds(line, &ascent, &descent, &leading);
		CGContextSetTextPosition(ctx, 8, (h - (ascent + descent)) / 2.0 + descent);
		CGContextSetFillColorWithColor(ctx, black);
		CTLineDraw(line, ctx);
		CFRelease(line);
		CFRelease(font);
		CGColorRelease(black);

		CGImageRef image = CGBitmapContextCreateImage(ctx);
		CGContextRelease(ctx);
		if (image == NULL) return -1;
		CFMutableDataRef buf = CFDataCreateMutable(NULL, 0);
		CGImageDestinationRef dest = CGImageDestinationCreateWithData(buf, CFSTR("public.png"), 1, NULL);
		if (dest == NULL) {
			CFRelease(buf);
			CGImageRelease(image);
			return -1;
		}
		CGImageDestinationAddImage(dest, image, NULL);
		bool ok = CGImageDestinationFinalize(dest);
		CFRelease(dest);
		CGImageRelease(image);
		if (!ok) {
			CFRelease(buf);
			return -1;
		}
		NSData *png = (__bridge NSData *)buf;
		void *copy = malloc(png.length);
		if (copy == NULL) {
			CFRelease(buf);
			return -1;
		}
		memcpy(copy, png.bytes, png.length);
		*out = copy;
		*outLen = (int)png.length;
		CFRelease(buf);
		return 0;
	}
}
*/
import "C"
import (
	"bytes"
	"errors"
	"unsafe"
)

const (
	maxEdge   = 8192
	maxPixels = 16 << 20
)

// Available reports whether Recognize uses Vision. It is true on macOS.
func Available() bool { return true }

// Recognize reads line heights from a PNG, JPEG or WebP. An image with
// no text returns empty lines and a nil error. The pixel size is the
// oriented size.
func Recognize(data []byte) (w, h float64, lines []Line, err error) {
	if len(data) == 0 || len(data) > MaxBytes {
		return 0, 0, nil, errors.New("rasterfit: image empty or too large")
	}
	png := bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	jpeg := bytes.HasPrefix(data, []byte("\xff\xd8\xff"))
	webp := len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	if !png && !jpeg && !webp {
		return 0, 0, nil, errors.New("rasterfit: unsupported image format")
	}
	r := C.vellum_recognize(unsafe.Pointer(&data[0]), C.int(len(data)), maxEdge, maxPixels)
	if r.err != nil {
		msg := C.GoString(r.err)
		C.free(unsafe.Pointer(r.err))
		return 0, 0, nil, errors.New(msg)
	}
	defer func() {
		if r.lines != nil {
			C.free(unsafe.Pointer(r.lines))
		}
	}()
	if r.width <= 0 || r.height <= 0 {
		return 0, 0, nil, errors.New("rasterfit: not an image")
	}
	out := make([]Line, 0, int(r.lineCount))
	base := unsafe.Pointer(r.lines)
	for i := 0; i < int(r.lineCount); i++ {
		ln := (*C.vellum_ocr_line)(unsafe.Add(base, uintptr(i)*unsafe.Sizeof(C.vellum_ocr_line{})))
		if ln.chars <= 0 || !(ln.height > 0) {
			continue
		}
		out = append(out, Line{Height: float64(ln.height), Chars: int(ln.chars)})
	}
	return float64(r.width), float64(r.height), out, nil
}

// RenderText draws text in Helvetica Bold on white and returns a PNG.
// Tests and the raster-fit journey use it as a screenshot fixture.
func RenderText(text string, fontPx float64, w, h int) ([]byte, error) {
	if text == "" || w <= 0 || h <= 0 || !(fontPx > 0) || w > 8000 || h > 8000 {
		return nil, errors.New("rasterfit: bad text fixture")
	}
	ctext := C.CString(text)
	defer C.free(unsafe.Pointer(ctext))
	var buf unsafe.Pointer
	var n C.int
	if C.vellum_render_png(ctext, C.double(fontPx), C.int(w), C.int(h), &buf, &n) != 0 {
		return nil, errors.New("rasterfit: could not draw text")
	}
	defer C.free(buf)
	return C.GoBytes(buf, n), nil
}
