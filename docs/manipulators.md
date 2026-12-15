# Manipulators and encoding

Reference for every Glide query parameter, pipeline order, fit mode, color format, dimension unit and output codec supported by `laravel-go-glide`.

## Pipeline order

`glide.DefaultManipulators` runs the 14 manipulators in the exact order of `league/glide` 4.2.1:

1. `Orientation` (`or`)
2. `Crop` (`crop`)
3. `Size` (`w`, `h`, `fit`, `dpr`)
4. `Brightness` (`bri`)
5. `Contrast` (`con`)
6. `Gamma` (`gam`)
7. `Sharpen` (`sharp`)
8. `Filter` (`filt`)
9. `Flip` (`flip`)
10. `Blur` (`blur`)
11. `Pixelate` (`pixel`)
12. `Watermark` (`mark`, `markw`, `markh`, `markx`, `marky`, `markpad`, `markfit`, `markpos`, `markalpha`, `dpr`)
13. `Background` (`bg`)
14. `Border` (`border`, `dpr`)

Finally, `Encoder` encodes the raster according to `fm` and `q`.

## Query parameters

| Parameter | Values | Default / Notes |
| --- | --- | --- |
| `or` | `auto`, `0`, `90`, `180`, `270` | `auto` applies EXIF orientation; `90`, `180`, `270` rotate clockwise. |
| `crop` | `width,height,x,y` | Pre-resize rectangle clamped to image bounds; invalid coordinates are ignored. |
| `w`, `h` | Positive integers | Missing axis preserves aspect ratio. Scaled by `dpr` and capped by `MaxImageSize` and `Limits`. |
| `fit` | `contain`, `max`, `fill`, `fill-max`, `stretch`, `cover`, `cover-<pos>`, `crop`, `crop-<pos>`, `crop-<x>-<y>`, `crop-<x>-<y>-<zoom>` | Defaults to `contain`. Anchor positions are `top-left`, `top`, `top-right`, `left`, `center`, `right`, `bottom-left`, `bottom`, `bottom-right`. Focal `x`/`y` are `0..100`; `zoom` is capped at `Limits.MaxCropZoom`. |
| `dpr` | Decimal in `(0, 8]` | Defaults to `1.0`. Further capped by `Limits.MaxDPR`. |
| `bri` | Integer `-100..100` | Out-of-range or non-integer values are ignored. |
| `con` | Integer `-100..100` | Out-of-range or non-integer values are ignored. |
| `gam` | Float `0.1..9.99` | Out-of-range values are ignored. |
| `sharp` | Numeric `0..100` | Out-of-range values are ignored. |
| `filt` | `greyscale`, `sepia` | Unknown values are ignored. |
| `flip` | `h`, `v`, `both` | Horizontal mirror, vertical mirror, or both. |
| `blur` | Numeric `0..100` | Effective Gaussian passes are capped at `Limits.MaxBlur` (default 32). |
| `pixel` | Numeric `0..1000` | Block pixelation size; `0` or `1` is a no-op. |
| `mark` | Relative path inside `Watermarks` disk | Ignored if no `Watermarks` disk is configured or file does not exist; traversal returns `ErrInvalidPath`. |
| `markw`, `markh` | Pixels (`* dpr`) or `0..100` `w`/`h` | Watermark resize target, bounded by `MaxWatermarkDimension` and `MaxWatermarkPixels`. |
| `markx`, `marky`, `markpad` | Pixels (`* dpr`) or `0..100` `w`/`h` | `markpad` sets both `markx` and `marky`. |
| `markfit` | `contain`, `max`, `stretch`, `crop`, `crop-<pos>` | Defaults to `contain`. |
| `markpos` | 9 anchor positions | Defaults to `bottom-right`. |
| `markalpha` | Numeric `0..100` | Opacity percentage; defaults to `100`. |
| `bg` | Glide color string | Composites transparent pixels onto the background color. |
| `border` | `<width>,<color>,<method>` | Defaults: color `ffffff`, method `overlay`. Methods: `overlay`, `shrink`, `expand`. |
| `p` | Comma-separated preset names | Merged in order over `Defaults`, then overridden by explicit request params. |
| `fm` | `jpg`, `pjpg`, `png`, `gif`, `webp`, `tiff` | Case-insensitive. Defaults to source format or `jpg`. Unknown format returns `ErrInvalidFormat`; `avif`, `heic`, `jxl` return `ErrUnsupportedFormat`. |
| `q` | Numeric `0..100` | Defaults to `85` (`DefaultQuality`). Applies to lossy `jpg`/`pjpg`/`webp`. |

## Colors and dimensions

`ParseColor` accepts:

- CSS named colors (case-insensitive, e.g. `navy`, `rebeccapurple`);
- 3-digit hex (`000`, `fff`, expanded as `$v.$v` matching `league/glide` 4.2.1);
- 4-digit ARGB (`5000`, first digit `/ 10` for alpha);
- 6-digit hex (`ff8040`);
- 8-digit ARGB (`500000ff`, first two digits `/ 100` for alpha).

Unrecognized values fall back to transparent white `rgba(255, 255, 255, 0)`.

`ParseDimension` accepts positive numeric pixels (multiplied by `dpr`) or relative percentages `0w`..`100w` and `0h`..`100h` of the target image's width or height.

## Encoding and rasterizer notes

Image decoding, transforms and encoding run in pure Go via [laravel-go-image](https://oss.bowerbird.si/go-image/).

- Supported output formats: JPEG (`jpg`, `pjpg`), PNG (`png`), GIF (`gif`), WebP (`webp`) and TIFF (`tiff`).
- `pjpg` writes baseline `image/jpeg` and uses `.jpg` when `CacheWithFileExtensions` is enabled.
- `avif`, `heic` and `jxl` return `glide.ErrUnsupportedFormat` (`415 Unsupported Media Type` over HTTP).
