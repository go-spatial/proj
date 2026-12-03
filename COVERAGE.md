# Coverage

What the transformation API covers, measured by the tests against PROJ
(`reference_test.go`, data from `internal/cmd/genreference`). Numbers are for
the registry built from PROJ 9.9.0 with EPSG v13.102 and ESRI ArcGIS Pro 3.6.

## Coordinate reference systems

| | Total (not deprecated) | Matching PROJ | Share |
|---|---:|---:|---:|
| EPSG projected | 5417 | 5387 | 99.45% |
| ESRI projected | 1123 | 1055 | 93.94% |
| EPSG and ESRI geographic (2D and 3D) with a PROJ string | 1159 | 1159 build | |

"Matching PROJ" means every reference point of the CRS (three points in its
area of use) is within 1 mm of PROJ and comes back within 1e-9 degrees.
Deprecated codes are in the registry and can be used, but are not counted.

### EPSG projected CRSs not covered (30)

PROJ itself cannot write these as a PROJ string (21):

| Method | CRSs |
|---|---|
| Lambert Conic Conformal (West Orientated) | 15 |
| Polar Stereographic (variant C) | 2 |
| Bonne (South Orientated) | 2 |
| Tunisia Mining Grid | 1 |
| Lambert Conic Near-Conformal | 1 |

The full list of the 21 codes: 2218, 2221, 2296, 2299, 2301, 2303, 2304,
2305, 2306, 2307, 2963, 2985, 2986, 3052, 3053, 3144, 3145, 3173, 5017,
22300, 22700. So 5396 of 5417 (99.6%) is the most any PROJ-string based
implementation can reach.

Azimuthal equidistant, `aeqd` (9): 3295, 3993 (Guam) and 27701 to 27707
(Equi7 grids). The ellipsoidal form needs Karney's geodesic algorithms
(`geodesic.c`), which are not ported yet; `operations/Aeqd.go` is the
commented-out start of the port.

### ESRI projected CRSs not covered (68)

* `aeqd` (10), as above.
* World and novelty projections not ported: comill, crast, eck1, eck2, eck3,
  eck5, gall, gnom, loxim, mbtfpq, natearth, natearth2, nsper, patterson,
  peirce_q, qua_aut, spilhaus, times, tpeqd, vandg, wag7, wink1, wink2 (2 CRSs
  each), geos, igh, igh_o (1 each).
* PROJ cannot write a PROJ string (7): Berghaus Star, Cube, Fuller, Tobler
  Cylindrical I and II, Hammer Aitoff (2).
* ESRI:53025 and ESRI:54025 (Hotine two-point with a 40 degree origin), which
  PROJ also rejects.

## Projection methods

Ported or existing, all checked against PROJ:

aea, leac, airy, august, aitoff, bonne, cass (and `+hyperbolic`), cea, col_urban,
eck4, eck6, eqc (spherical and ellipsoidal), eqdc, eqearth, etmerc, gn_sinu,
krovak, mod_krovak, labrd, laea, lcc (1SP and 2SP), mbtfps, merc, mill, moll,
nzmg, omerc (variants A and B, `+no_uoff`, `+gamma`, two-point), ortho
(spherical, ellipsoidal, local orthographic with `+alpha` and `+k`), poly,
robin, sinu, somerc, stere (polar with `+lat_ts`, oblique, equatorial), sterea,
tmerc (exact and `+approx`), tmerczoned, ups, utm (`+zone`, `+south`, `+approx`),
wag4, wag5, wintri, and longlat (latlong, lonlat, latlon).

## Parameters

Honoured in both directions: `+x_0 +y_0 +k_0/+k +lon_0 +lat_0 +lat_1 +lat_2
+lat_ts +alpha +gamma +lonc +zone +south`, `+units` and `+to_meter`, `+pm`
(named or decimal degrees), `+axis` (any order and sign), `+ellps +a +b +rf +f
+es +e +R` and `+R_A` and its relatives, `+datum` (by name), `+towgs84` (3 or
7 parameters), `+nadgrids=@null`.

## Accuracy achieved (measured by the tests)

| Check | Tolerance in the tests | Largest difference found |
|---|---|---|
| Projection, same datum, against PROJ (19,525 points) | 1 mm | 0.024 mm |
| Round trip through a projection | 1e-9 degrees | 4.9e-10 degrees |
| Our inverse against PROJ's inverse | (reported) | 5.4e-11 degrees |
| Datum shift by area of use against cs2cs without grids (8,322 points) | 1 mm | 0.76 mm |
| PROJ's list of pivot operations between two non-WGS 84 datums (508 pairs) | (reported) | 483 identical |
| WKT1 (OGC and Esri) against the registry definition (1282) | 1 mm | 0.021 mm |

The datum shift checks run cs2cs with authority codes and no grid file
visible to PROJ, and the library chooses an operation per point the way
`proj_trans` does. Largest difference per datum family:

| Family | Largest difference |
|---|---|
| NAD83 (662 points, CONUS, Alaska, Hawaii, Puerto Rico, offshore) | 0.006 mm |
| NAD83(HARN), NAD83(2011), NAD83(CSRS) | 0.006 mm |
| NAD27 | 0.007 mm |
| ED50 (664 points, 33 operations used) | 0.007 mm |
| OSGB36 | 0.75 mm |
| DHDN, Tokyo, GDA94, S-JTSK, Pulkovo 1942, NZGD49, SAD69, Arc 1960, Indian 1975 | 0.008 mm |
| Pairs: NAD83 and HARN, NAD83 and 2011, HARN and 2011, NAD27 and NAD83 | 0.11 mm |
| Pairs: ED50 and ETRS89, OSGB36 and ED50 | 0.76 mm |
| Every geographic CRS with candidates, 3 points each (2,199 points, 398 operations) | 0.74 mm |
| Projected: state plane NAD83 and HARN in feet, UTM, from and to EPSG:4326 | within the above |

The sub-millimetre OSGB36 differences come from the 7-parameter Helmert with
a large scale and rotation, evaluated at height 0 as PROJ does; the rest are
floating point.

col_urban and labrd have inverses that are approximations in EPSG's formulas
and in PROJ (they close to about 4e-9 degrees, 0.4 mm); for those two the
round trip is held to PROJ's own closure and our inverse agrees with PROJ's.

A round trip through a datum shift with rotations or scale closes to about
1e-8 degrees (1 mm), because points are taken at height 0 in both
directions, as PROJ does for two-dimensional input.

## Not covered

* **Grid shifts** (NADCON, NTv2, OSTN15, HARN, geoid grids). The library
  does what PROJ does with no grid installed: it chooses among the grid-free
  operations. 1,150 non-deprecated registry entries have a grid-based
  operation that PROJ would prefer when its grid is installed;
  `Transformer.Accuracy()` reports it (`Approximate` and a note). Among them
  is the NAD83 family: the per-state "NAD83 to WGS 84 (n)" operations are
  derived from the HARN grids, so without grids PROJ uses the null
  transformation for NAD83 in the conterminous states, and so does the
  library.
* **Datums with no grid-free transformation to WGS 84** (for example
  Anguilla 1957): PROJ's ballpark (no shift) is used and `Accuracy()` says
  so. 1,612 non-deprecated entries are in this case.
* **Grid-free operations that are not Helmerts** (geographic offsets,
  time-dependent Helmerts): left out of the candidates, which affects 25
  non-deprecated entries on 12 datums; `Accuracy()` notes it.
* **Pivots other than WGS 84.** Between two datums with no direct operation,
  the library combines each side's operations to WGS 84, as PROJ does when
  WGS 84 is the hub. PROJ also routes through other hubs (ETRS89, ED50,
  EST92, LKS94); in 25 of the 508 pairs tested its list differs for that
  reason. Storing those routes would add about 11,000 datum pairs.
* **Area of interest of the pair.** PROJ orders and filters a pair's
  operations by the smaller of the two CRS extents. The library stores each
  CRS's list as PROJ orders it for that CRS, so with two CRSs of different
  extents the order can differ in ties and in the fallback outside every
  area.
* **An explicit `+towgs84` on one side and candidates on the other** is
  approximated as each candidate followed by the explicit terms; PROJ
  builds such a pipeline the same way for a BoundCRS, but the ballpark
  case uses the WGS 84 ellipsoid.
* **Heights**, vertical CRSs, geocentric CRSs and compound CRSs beyond their
  horizontal part.
* **WKT2** is accepted only when it carries an EPSG or ESRI `ID`.
* **Authority axis order**: always GIS order (see the README).
