# thumbnailer cli

## [0.3.1] (2026-12-05)

Localhosted web app for displaying thumbnails in a grid layout. 

Using https://github.com/libvips/libvips [8.19] with https://github.com/cshum/vipsgen 
and https://github.com/bfabiszewski/libmobi for Mobipocket/Kindle, https://djvu.sourceforge.net (DjVuLibre) for DjVu

Windows (executable alongside DLLs) and Linux (AppImage), refer to BUILDING.md


### Supported media formats

* jpeg, png, gif, webp, bmp, heic, avif, svg, tiff, jp2, jxl
* pdf, epub, mobi, azw3, djvu
* [untested] azw, azw4, pdb, prc
* [slow] raw image formats


### Module notes

ImageMagick (vips-magick < libMagickCore) is required for formats without a dedicated loader (such as bmp). 
Refer to https://github.com/libvips/libvips/blob/master/libvips/foreign/magickload.c


### Manual

```
./thumbnailer [<flags>] <root path containing media>
	-h for help
```

* Refer to server info printed and open link in browser

* Click thumbnail to open lightbox

* Large collections are split into pages of 1000 items (-ps; 0 for a single page), a folder is kept on one page where it fits

#### Key bindings
##### Lightbox
```
<-		previous

->		next

l		rotate left

r		rotate right

+/wheel	zoom in

-/wheel	zoom out

any		exit lightbox

mouseLeft	open image in new tab
```
##### Grid
```
mouseRight	open file in native app

m		folder menu (type to filter, up/down, enter to jump, esc to close)

<- / ->		previous / next page

tab		next thumbnail (shift+tab: previous), starting at the folder after a menu jump

enter/space	open focused thumbnail in lightbox; closing it focuses the last image shown

menu key	open focused thumbnail's file in native app (as mouseRight)
```

#### Image Presets

```
none	the default, no resizing
hd		target 1080p (~2 MP)
4k		target 2160p (~8 MP)

There is a performance trade-off, albeit for non-local client (mobile device) a recode might serve more efficiently.
```


### Future plans, pending features & issues

* refactor, especially conditional processing
	* see https://github.com/libvips/libvips/blob/master/libvips/foreign/dcrawload.c#L57 and other loaders for suffix enumerations

* search / index via menu
	* by extension / format
	* cross-page search: find in page (ctrl+f) only covers the current page since pagination (-ps), item names on other pages aren't found

* caching flag
	* for example using sqlite

* add more filetypes
	* https://github.com/h2non/filetype.py

* consider config defaults for ip:port and such

* djvu: rare crash inside DjVuLibre (Windows; refcount on a freed object, likely a race between concurrent renders), not reproducible so far
	* possible mitigation: one render at a time (djvuMaxDocs = 1)

* raw image handling
	* Most time is spent in dcraw, so performance isn't that much better than the previous solution with imagemagick.
	* https://www.libvips.org/2025/12/04/What's-new-in-8.18.html

* ui option, such as luart [ in a custom repo ]
	* ideally bi-directional IPC with dynamic updates


### License

thumbnailer is free software: you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version.
thumbnailer is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the GNU General Public License for more details.
You should have received a copy of the GNU General Public License along with thumbnailer. If not, see <http://www.gnu.org/licenses/>
