# Link preview fonts

Both fonts are under the SIL Open Font License 1.1 (see the `OFL-*.txt` next to each). They are
embedded in the server binary to draw link preview images.

- `InstrumentSerif-Regular.ttf`: unmodified, from
  https://github.com/google/fonts/tree/main/ofl/instrumentserif
- `Inter-Regular-Subset.ttf`: a modified version of Inter from
  https://github.com/google/fonts/tree/main/ofl/inter, fixed at weight 400 and optical size 14
  (what Google Fonts serves the web app) and cut down to Latin, Greek, Cyrillic and common
  punctuation. Neither font declares a Reserved Font Name. To rebuild it with fonttools:

  ```sh
  fonttools varLib.instancer 'Inter[opsz,wght].ttf' wght=400 opsz=14 -o Inter-inst.ttf
  pyftsubset Inter-inst.ttf --layout-features='kern,liga,calt' --output-file=Inter-Regular-Subset.ttf \
    --unicodes='U+0020-007E,U+00A0-024F,U+0370-03FF,U+0400-04FF,U+1E00-1EFF,U+2000-206F,U+20A0-20CF,U+2122'
  ```
