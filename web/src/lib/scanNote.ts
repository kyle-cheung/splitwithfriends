// Remembers that this device has sent a receipt photo with the AI provider note
// on screen, which is what allows a camera button to skip straight to the camera.
const PHOTO_SENT_KEY = 'swf_scan_photo_sent';

export function hasSentScanPhoto(): boolean {
  try {
    return window.localStorage.getItem(PHOTO_SENT_KEY) === '1';
  } catch {
    return false;
  }
}

export function rememberScanPhotoSent(): void {
  try {
    window.localStorage.setItem(PHOTO_SENT_KEY, '1');
  } catch {
    // Storage blocked: the scan screen is simply shown again next time.
  }
}
