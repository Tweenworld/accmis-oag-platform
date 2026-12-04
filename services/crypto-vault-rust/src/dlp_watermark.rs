use image::{
    codecs::png::{CompressionType, FilterType, PngEncoder},
    ColorType, ImageEncoder, RgbaImage,
};
use sha2::{Digest, Sha256};
use zeroize::Zeroizing;

const fn build_ascii_font() -> [[u8; 7]; 96] {
    let mut table = [[0u8; 7]; 96];
    let mut i = 0usize;
    while i < 96 {
        let ch = (i as u8 + 32) as char;
        table[i] = match ch {
            'A' => [0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11],
            'B' => [0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E],
            'C' => [0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E],
            'D' => [0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C],
            'E' => [0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F],
            'F' => [0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10],
            'G' => [0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F],
            'H' => [0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11],
            'I' => [0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E],
            'K' => [0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11],
            'L' => [0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F],
            'M' => [0x11, 0x1B, 0x15, 0x11, 0x11, 0x11, 0x11],
            'N' => [0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11],
            'O' => [0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E],
            'P' => [0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10],
            'R' => [0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11],
            'S' => [0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E],
            'T' => [0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04],
            'U' => [0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E],
            'V' => [0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04],
            'W' => [0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11],
            'X' => [0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11],
            'Y' => [0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04],
            '0' => [0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E],
            '1' => [0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E],
            '2' => [0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F],
            '3' => [0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E],
            '4' => [0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02],
            '5' => [0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E],
            '6' => [0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E],
            '7' => [0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08],
            '8' => [0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E],
            '9' => [0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C],
            '-' => [0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00],
            ':' => [0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00],
            '.' => [0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C],
            '|' => [0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04],
            _ => [0x00; 7],
        };
        i += 1;
    }
    table
}

static ASCII_FONT_5X7: [[u8; 7]; 96] = build_ascii_font();

#[inline(always)]
fn glyph_o1(ch: char) -> &'static [u8; 7] {
    let idx = (ch.to_ascii_uppercase() as u32).saturating_sub(32) as usize;
    ASCII_FONT_5X7.get(idx).unwrap_or(&ASCII_FONT_5X7[0])
}

#[allow(clippy::too_many_arguments)]
pub fn render_watermarked_png_tile(
    source_frame: &RgbaImage,
    tile_size_px: u32,
    page_number: i32,
    tile_x: i32,
    tile_y: i32,
    viewer_staff_id: &str,
    viewer_ip: &str,
    rendered_at_eat: &str,
) -> Result<(Vec<u8>, i32, i32), String> {
    let size = tile_size_px.clamp(256, 1024);
    let size_usize = size as usize;
    let row_stride = size_usize * 4;
    // Plaintext evidence pixels: zeroed on drop (DropGuard semantics, AGENTS.md §9.6).
    let mut raw_rgba = Zeroizing::new(vec![0u8; row_stride * size_usize]);

    // Fill warm archival paper background (#FBF9F5) via 4-byte chunk pattern
    for px in raw_rgba.as_chunks_mut::<4>().0 {
        px.copy_from_slice(&[251, 249, 245, 255]);
    }

    let (w, h) = source_frame.dimensions();
    let grid_cols = i32::try_from(w.max(1).div_ceil(size)).unwrap_or(i32::MAX);
    let grid_rows = i32::try_from(h.max(1).div_ceil(size)).unwrap_or(i32::MAX);
    if tile_x < 0 || tile_y < 0 || tile_x >= grid_cols || tile_y >= grid_rows {
        return Err(format!("ERR_TILE_OUT_OF_RANGE: ({tile_x},{tile_y}) outside {grid_cols}x{grid_rows} grid"));
    }
    {
        let src_x = (tile_x as u32) * size;
        let src_y = (tile_y as u32) * size;
        let copy_w = size.min(w - src_x) as usize;
        let copy_h = size.min(h - src_y) as usize;

        // Direct row-by-row memcpy without allocating an intermediate cropped RgbaImage
        let src_raw = source_frame.as_raw();
        let src_stride = (w as usize) * 4;
        let copy_bytes = copy_w * 4;
        let src_x_bytes = (src_x as usize) * 4;
        for row in 0..copy_h {
            let src_off = ((src_y as usize) + row) * src_stride + src_x_bytes;
            let dst_off = row * row_stride;
            raw_rgba[dst_off..dst_off + copy_bytes]
                .copy_from_slice(&src_raw[src_off..src_off + copy_bytes]);
        }
    }

    let banner = format!(
        "OAG/ACC DLP | {viewer_staff_id} | {viewer_ip} | {rendered_at_eat} | P{page_number}:{tile_x},{tile_y}"
    );
    const INK_R: u16 = 139 * 64;
    const INK_G: u16 = 30 * 64;
    const INK_B: u16 = 30 * 64;

    // Direct slice pixel blending with >> 8 bitshift instead of per-pixel bounds-checked put_pixel
    for band in 0..4u32 {
        let mut cx = 12u32;
        let base_y = 48 + band * 112;
        for ch in banner.chars() {
            if cx + 12 >= size {
                break;
            }
            let bitmap = glyph_o1(ch);
            for (gy, row_bits) in bitmap.iter().enumerate() {
                for gx in 0..5u32 {
                    if (row_bits >> (4 - gx)) & 1 == 1 {
                        for dy in 0..2u32 {
                            for dx in 0..2u32 {
                                let px = cx + gx * 2 + dx;
                                let py = base_y.saturating_sub(px / 5) + (gy as u32) * 2 + dy;
                                if px < size && py < size {
                                    let off = (py as usize) * row_stride + (px as usize) * 4;
                                    let r = &mut raw_rgba[off..off + 4];
                                    r[0] = ((u16::from(r[0]) * 192 + INK_R) >> 8) as u8;
                                    r[1] = ((u16::from(r[1]) * 192 + INK_G) >> 8) as u8;
                                    r[2] = ((u16::from(r[2]) * 192 + INK_B) >> 8) as u8;
                                    r[3] = 255;
                                }
                            }
                        }
                    }
                }
            }
            cx += 11;
        }
    }

    // Invisible LSB forensic steganographic marker on row 0
    let session_hash = Sha256::digest(banner.as_bytes());
    for (idx, byte) in session_hash.iter().enumerate() {
        if idx < size_usize {
            let off = idx * 4;
            raw_rgba[off] = (raw_rgba[off] & 0xFE) | (byte & 1);
            raw_rgba[off + 3] = 255;
        }
    }

    let mut png_bytes = Vec::with_capacity(32 * 1024);
    let encoder = PngEncoder::new_with_quality(&mut png_bytes, CompressionType::Fast, FilterType::Sub);
    encoder
        .write_image(raw_rgba.as_slice(), size, size, ColorType::Rgba8.into())
        .map_err(|e| format!("ERR_TILE_PNG_ENCODE: {e}"))?;

    Ok((png_bytes, grid_cols, grid_rows))
}
