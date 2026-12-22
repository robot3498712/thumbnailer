# thumbnailer cli

## [0.4.0] (2026-12-22)

Localhosted web app for displaying thumbnails in a grid layout. 

Using https://github.com/libvips/libvips [8.19] with https://github.com/cshum/vipsgen 
and https://github.com/bfabiszewski/libmobi for Mobipocket/Kindle, https://djvu.sourceforge.net (DjVuLibre) for DjVu

Windows (executable alongside DLLs) and Linux (AppImage), refer to BUILDING.md

Screenshots: [wiki](../../wiki)


### Supported media formats

* jpeg (jpg, jpe, jfif), png, gif, webp, bmp, heic (heif, hif), avif, svg, svgz, tiff (tif), jp2, j2k, jxl
* psd, tga, ico (via ImageMagick; psd: the flattened image)
* pdf, epub, mobi, azw3, azw, prc, pdb, djvu
	* pdb is a generic Palm container: only Mobipocket and PalmDOC content is supported, not eReader, zTXT, Plucker and others
* [untested] azw4
* DRM is not supported, by design
* raw image formats, via the embedded camera preview, else the sensor data decoded at half size (LibRaw; full size for small sensors)
	* [unsupported] x3f (Sigma Foveon), not supported by LibRaw
	* [unsupported] ari (ARRIRAW): the Alexa Mini sample tested isn't read by LibRaw 0.22 (Windows); the AppImage (LibRaw 0.20) decodes it, ungraded (flat)
	* [untested] fff, cap, cin, k25, mdc, ori, pxn


### Module notes

ImageMagick (vips-magick < libMagickCore) is required for formats without a dedicated loader (such as bmp). 
Refer to https://github.com/libvips/libvips/blob/master/libvips/foreign/magickload.c


### Manual

```
./thumbnailer [<flags>] [<root path containing media>]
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

s		settings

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

Presets only shrink images larger than the target; smaller ones (such as small raw previews) are served as they are.
There is a performance trade-off, albeit for non-local client (mobile device) a recode might serve more efficiently.
```


#### Settings

The gear button (or s) opens the settings: thumbnail width, sorting, lightbox size (preset), items per page, cropping, folders. No restart needed.

* Changes apply to this device (browser) only, and are remembered there
* Save settings as default: for the next start (configuration file), and all devices without own settings
* Make this the default folder: opened if none is given (shown unless it already is)
* Reset: back to the defaults
* Rescan: look for new, changed or removed files
* "Ignore subfolders" is a view setting, not an access restriction: with `-cd`, a device may still turn it off
* Path, network and password options are only available on the command line and in the configuration file
* Thumbnails are cached by the browser for up to a day


#### Configuration file

Optional defaults for any of the flags (-h), which take precedence when given on the command line.

* Windows: `%AppData%\thumbnailer\config`
* Linux: `~/.config/thumbnailer/config`
* or any other file: `-c <file>`

The easiest way to set them is adding `-save` to a command:

```
./thumbnailer -w 150 -o <path> -save
	saves these flags and the path as defaults, and starts as usual

./thumbnailer
	starts with the saved defaults

./thumbnailer -w 250 -save
	without a path: only saves, and exits. Other defaults are kept; a built-in default value (here: 250) removes it from the file
```

Or edit the file:

```
# name = value, names as the flags; path: folder to open if none is given
path = /home/user/Pictures
w = 300
sd = true
```

#### Network access

By default, the app is only reachable from the same machine (localhost). To open it from other devices, set the address(es) to listen on:

```
-i 192.168.1.10		a single address
-i localhost,10.0.0.1	several, such as localhost and a VPN address
-i ""			all
```

* An address that is unavailable at startup (such as a VPN that is down) is skipped, as long as another one works
* Other devices may use the ip or a local name (without a dot, or ending in .local, .lan, .internal, .home.arpa); any other host name has to be added: `-hosts pics.example.com` (`*` for any)
	* reverse proxy: pass on the original Host header

#### Password

Optional; a password or PIN, without a user name.

```
./thumbnailer -setpass
	set, change or (if left empty) remove the password
```

* Once set, login is required on every start, unless disabled with `-auth=false`
* A login is valid until the browser session ends or the app exits
* The configuration file only contains a salted hash. A short PIN can still be guessed from it by someone with access to that file, a long password can't
* Repeated wrong attempts are delayed
* The connection is plain http: fine on the same machine or through a VPN, but on a shared network others may be able to read along, including the password. In this case use a VPN, or a reverse proxy with https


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

* djvu: rare crash inside DjVuLibre (Windows; refcount on a freed object, likely a race between concurrent renders), not reproducible so far
	* possible mitigation: one render at a time (djvuMaxDocs = 1)

* raw image handling
	* files without a sufficient embedded preview (such as DNG with a small one) are decoded from the sensor data, at half size a fraction of a second, at full size seconds
	* https://www.libvips.org/2025/12/04/What's-new-in-8.18.html

* ui option, such as luart [ in a custom repo ]
	* ideally bi-directional IPC with dynamic updates


### License

thumbnailer is free software: you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version.
thumbnailer is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the GNU General Public License for more details.
You should have received a copy of the GNU General Public License along with thumbnailer. If not, see <http://www.gnu.org/licenses/>
