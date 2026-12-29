export interface CompressReceiptOptions {
  maxDimension?: number;
  quality?: number;
  maxBytes?: number;
}

const DEFAULT_MAX_DIMENSION = 1600;
const DEFAULT_QUALITY = 0.82;
const DEFAULT_MAX_BYTES = 4.5 * 1024 * 1024;
const SMALL_FILE_THRESHOLD_BYTES = 500 * 1024;
const PASSTHROUGH_MIME_TYPES = new Set(['image/jpeg', 'image/png', 'image/webp']);

function loadImage(url: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error('Failed to decode image'));
    img.src = url;
  });
}

function canvasToJpegBlob(canvas: HTMLCanvasElement, quality: number): Promise<Blob | null> {
  return new Promise((resolve) => {
    canvas.toBlob((blob) => resolve(blob), 'image/jpeg', quality);
  });
}

/**
 * Pure browser client-side receipt image compression helper.
 * Scales down large photos to `maxDimension` and re-encodes as `image/jpeg`
 * (retrying at lower quality if still above `maxBytes`).
 * Gracefully falls back to the original file if running outside a browser
 * or if image decoding fails, allowing backend validation to handle it.
 */
export async function compressReceiptImage(
  file: File,
  options?: CompressReceiptOptions,
): Promise<File> {
  if (
    typeof document === 'undefined' ||
    typeof Image === 'undefined' ||
    typeof URL === 'undefined' ||
    typeof URL.createObjectURL !== 'function'
  ) {
    return file;
  }

  const maxDimension = Math.max(
    1,
    Math.trunc(options?.maxDimension ?? DEFAULT_MAX_DIMENSION),
  );
  const initialQuality = Math.min(
    1,
    Math.max(0.1, options?.quality ?? DEFAULT_QUALITY),
  );
  const maxBytes = Math.max(1, options?.maxBytes ?? DEFAULT_MAX_BYTES);

  const objectUrl = URL.createObjectURL(file);
  try {
    const img = await loadImage(objectUrl);
    const naturalWidth = img.naturalWidth || img.width;
    const naturalHeight = img.naturalHeight || img.height;

    if (naturalWidth <= 0 || naturalHeight <= 0) {
      return file;
    }

    const largestSide = Math.max(naturalWidth, naturalHeight);
    const isPassthroughFormat = PASSTHROUGH_MIME_TYPES.has(file.type.toLowerCase());

    // Already a compact web-ready image within dimension and byte limits.
    if (
      isPassthroughFormat &&
      file.size <= SMALL_FILE_THRESHOLD_BYTES &&
      file.size <= maxBytes &&
      largestSide <= maxDimension
    ) {
      return file;
    }

    const scale = largestSide > maxDimension ? maxDimension / largestSide : 1;
    const targetWidth = Math.max(1, Math.round(naturalWidth * scale));
    const targetHeight = Math.max(1, Math.round(naturalHeight * scale));

    const canvas = document.createElement('canvas');
    canvas.width = targetWidth;
    canvas.height = targetHeight;

    const ctx = canvas.getContext('2d');
    if (!ctx) {
      return file;
    }

    // Fill white background before drawing so transparent PNG/WebP receipts don't render black in JPEG.
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, targetWidth, targetHeight);
    ctx.drawImage(img, 0, 0, targetWidth, targetHeight);

    const qualities = [initialQuality];
    for (const fallbackQuality of [0.7, 0.55, 0.4]) {
      if (fallbackQuality < qualities[qualities.length - 1]) {
        qualities.push(fallbackQuality);
      }
    }

    let bestBlob: Blob | null = null;
    for (const q of qualities) {
      const blob = await canvasToJpegBlob(canvas, q);
      if (!blob) {
        continue;
      }
      bestBlob = blob;
      if (blob.size <= maxBytes) {
        break;
      }
    }

    if (!bestBlob) {
      return file;
    }

    // If no resizing occurred and re-encoding increased file size while original is already compliant, keep original.
    if (
      isPassthroughFormat &&
      scale === 1 &&
      file.size <= maxBytes &&
      bestBlob.size >= file.size
    ) {
      return file;
    }

    return new File([bestBlob], 'receipt.jpg', {
      type: 'image/jpeg',
      lastModified: Date.now(),
    });
  } catch {
    return file;
  } finally {
    URL.revokeObjectURL(objectUrl);
  }
}
