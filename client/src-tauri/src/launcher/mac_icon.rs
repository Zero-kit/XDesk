use base64::{engine::general_purpose::STANDARD, Engine};
use objc2::{rc::autoreleasepool, AllocAnyThread};
use objc2_app_kit::{
    NSBitmapImageFileType, NSBitmapImageRep, NSDeviceRGBColorSpace, NSGraphicsContext, NSWorkspace,
};
use objc2_foundation::{NSDictionary, NSPoint, NSRect, NSSize, NSString};

/// Render into a fixed-size bitmap on the picker worker. This avoids launching
/// a scripting process or loading an application-supplied icon into the WebView.
pub(super) fn png(path: &str) -> Option<String> {
    autoreleasepool(|_| {
        let image = NSWorkspace::sharedWorkspace().iconForFile(&NSString::from_str(path));
        // SAFETY: null planes ask AppKit to own the 32x32 interleaved RGBA
        // buffer. Zero row and pixel strides select the native layout.
        let bitmap = unsafe {
            NSBitmapImageRep::initWithBitmapDataPlanes_pixelsWide_pixelsHigh_bitsPerSample_samplesPerPixel_hasAlpha_isPlanar_colorSpaceName_bytesPerRow_bitsPerPixel(
                NSBitmapImageRep::alloc(), std::ptr::null_mut(), 32, 32, 8, 4, true, false,
                NSDeviceRGBColorSpace, 0, 0,
            )?
        };
        let context = NSGraphicsContext::graphicsContextWithBitmapImageRep(&bitmap)?;
        NSGraphicsContext::saveGraphicsState_class();
        NSGraphicsContext::setCurrentContext(Some(&context));
        image.drawInRect(NSRect::new(NSPoint::new(0., 0.), NSSize::new(32., 32.)));
        NSGraphicsContext::restoreGraphicsState_class();
        // SAFETY: the empty dictionary supplies no untyped property values.
        let data = unsafe {
            bitmap.representationUsingType_properties(
                NSBitmapImageFileType::PNG,
                &NSDictionary::new(),
            )?
        };
        (data.len() <= 48_000).then(|| STANDARD.encode(data.to_vec()))
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn system_app_icon_is_bounded_png() {
        let encoded = png("/System/Applications/Calculator.app").expect("app icon");
        assert!(encoded.len() <= 65_536);
        let bytes = STANDARD.decode(encoded).unwrap();
        assert_eq!(&bytes[..8], b"\x89PNG\r\n\x1a\n");
        assert_eq!(&bytes[16..24], &[0, 0, 0, 32, 0, 0, 0, 32]);
    }
}
