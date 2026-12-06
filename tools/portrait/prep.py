"""Regenerate the embedded portrait asset from a source photo.

    pip install opencv-python numpy
    python tools/portrait/prep.py path/to/photo.jpg assets/portrait.png

Writes a tightly cropped, grayscale tone map. The terminal renders it as a
monochrome photo in the theme's text color, so this step only decides *light*:

- gray = mix of the brightest channel and the mean, so faces lit by colored
  light (red on one side, blue on the other) keep detail on both sides;
- a black point pushes the dark backdrop to true black, which the renderer
  treats as "empty" so the subject floats on the terminal background;
- mild CLAHE adds local contrast so eyes/glasses survive the downsample.

The crop box is tuned for chrispfpnov2.jpg (864x864); adjust CROP for another
photo, then check the home page (press `p` to compare styles).
"""
import sys
import numpy as np
import cv2

CROP = (170, 20, 810, 723)  # left, top, right, bottom
BLACK_POINT = 0.10  # fraction of full scale mapped to pure black
GAMMA = 0.9

src, out = sys.argv[1], sys.argv[2]
img = cv2.imread(src).astype(np.float32) / 255  # BGR
l, t, r, b = CROP
img = img[t:b, l:r]

gray = 0.55 * img.max(axis=2) + 0.45 * img.mean(axis=2)
gray = np.clip((gray - BLACK_POINT) / (1 - BLACK_POINT), 0, 1) ** GAMMA
# Normalize so the brightest highlights use the full range.
gray = np.clip(gray / np.percentile(gray, 99.7), 0, 1)

g8 = (gray * 255).astype(np.uint8)
clahe = cv2.createCLAHE(clipLimit=1.6, tileGridSize=(6, 6))
eq = clahe.apply(g8).astype(np.float32) / 255
# CLAHE lifts the backdrop too; keep the original darks dark.
tone = np.where(gray < 0.04, gray, 0.6 * eq + 0.4 * gray)
tone = (np.clip(tone, 0, 1) * 255).astype(np.uint8)
# The renderer never samples above ~210px tall; 320 wide keeps the binary small.
h, w = tone.shape
tone = cv2.resize(tone, (320, round(h * 320 / w)), interpolation=cv2.INTER_AREA)
cv2.imwrite(out, tone)
print("saved", tone.shape)
