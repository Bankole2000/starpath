# Synthville: the synthetic dataset

Written by `go run ./apps/pipeline/cmd/synthgen` (apps/pipeline/internal/synth); never edit these files by hand.
`pipeline data import --synthetic` generates the same bytes and imports them offline.

- File: `synthville.osm.pbf`, 1407 bytes, SHA-256 `4d13759092f56aea907dd0f53e3835beb488765e6a29af5bdea8776929944c4c` (also in `synthville.osm.pbf.sha256`)
- Licence: CC0-1.0 (synthetic). Region: `synthetic`. Fictional: no real place, name or home.
- Location: open ocean near 0°N 0°E, bounding box 0.0020,0.0020 to 0.0060,0.0060 (lon,lat)
- Elements: 50 nodes, 16 ways, 1 relations

## Contents

| What | Where | For |
|---|---|---|
| 5 x 5 street grid, about 110 m blocks | streets Harbour Street, Mill Street, Market Street, Garden Street, Ridge Street; avenues First Avenue, Second Avenue, Third Avenue, Fourth Avenue, Fifth Avenue | routing |
| One-way streets | Mill Street (eastbound), Fourth Avenue (northbound) | routing |
| Height limit | Garden Street, maxheight 3.2 m | truck routing |
| Turn restriction | relation 5000: no left turn from Market Street eastbound into Third Avenue north | routing |
| Primary road | Market Street, split at Third Avenue | routing |
| Buildings with addresses and main entrances | 1 Mill Street, 12 Market Street, 7 Market Street, 21 Ridge Street | geocoding, entrances |
| Points of interest | Harbour Cafe, Synthville Pharmacy, Market Grocer, Ridge Fuel | search |
| Place | Synthville (town) | geocoding |

Every address is in Synthville, postcode 00001.
