# Species library: format and contribution guide

The species library ships inside the binary (`internal/library/data/*.json`). On startup, Open Rescue syncs it
into each rescue's database by `key`.

- **New library species** are added but stay hidden until the rescue turns them on (setup wizard step 3, or
  Settings → Species).
- **Library species the rescue has not edited** are updated to the latest library version.
- **Species the rescue has edited** (`customized`) are never overwritten. The rescue can "revert to library
  version" at any time.
- **Species removed from the library** stay in the rescue's database untouched.

**Care data is community-maintained and every entry starts with `"reviewed": false`.** It is a starting point,
not veterinary advice. Set `reviewed: true` only when an experienced keeper or a vet has checked that entry,
and mention who in the pull request.

## File shape

Any number of files may exist. Each one is `{ "species": [ ... ] }`, and keys must be unique across all files.

```json
{
  "species": [
    {
      "key": "ball-python",
      "group": "reptile",
      "common_name": "Ball python",
      "scientific_name": "Python regius",
      "variant_kind": "morph",
      "diet": "carnivore",
      "food_items": ["Hopper mouse (F/T)", "Rat pup (F/T)", "Weaned rat (F/T)", "Small rat (F/T)", "Medium rat (F/T)"],
      "feed_interval_juv_days": 7,
      "feed_interval_adult_days": 14,
      "temp_hot_f": 90,
      "temp_cool_f": 78,
      "humidity_min": 60,
      "humidity_max": 80,
      "uvb": "low",
      "min_enclosure": "4 × 2 × 2 ft for adults",
      "adult_size": "3–5 ft",
      "lifespan": "20–30+ years",
      "skill": 1,
      "venomous": false,
      "permit_note": "",
      "brumates": false,
      "common_in_rescue": true,
      "reviewed": false,
      "care_notes": "Short, practical notes (max ~500 characters).",
      "recurring": [{ "name": "Fecal parasite test", "interval_days": 365 }],
      "traits": [
        { "key": "clown", "kind": "gene", "name": "Clown", "inheritance": "recessive" },
        { "key": "pastel", "kind": "gene", "name": "Pastel", "inheritance": "codominant", "aliases": "" }
      ]
    }
  ]
}
```

## Field rules

| Field | Rule |
|---|---|
| `key` | Lowercase kebab-case, unique across the whole library, never renamed once released (it's the sync ID) |
| `group` | `reptile`, `amphibian`, `mammal`, `bird`, `fish` or `invertebrate` |
| `variant_kind` | `morph` (genes), `locality`, `breed` or `none`. It decides what `traits` mean and how the UI labels them |
| `diet` | `insectivore`, `carnivore`, `herbivore`, `omnivore`, `frugivore` or `piscivore` |
| `food_items` | 0–8 items, as the quick-log buttons will show them. Short names; `(F/T)` = frozen/thawed |
| `feed_interval_*_days` | Integer days between feedings, or `0` if it doesn't apply (free-fed, daily greens, etc.) |
| `temp_hot_f` / `temp_cool_f` | °F (converted to the rescue's units on display). `0` when not applicable (most mammals) |
| `humidity_min` / `humidity_max` | Percent, or `0` when not applicable |
| `uvb` | `none`, `low`, `medium` or `high` (roughly Ferguson zones 1, 2, 3 and 4) |
| `skill` | 1 = beginner, 2 = intermediate, 3 = experienced only |
| `venomous` | `true` for medically significant venom. Rear-fanged mildly venomous colubrids (e.g. hognose) are `false` and get a note |
| `permit_note` | Generic legal flag ("Regulated in many states; check local law"). Never claim a specific law unless certain |
| `brumates` | `true` if a seasonal fast or brumation is normal. This suppresses refusal alerts while the animal is toggled as brumating |
| `common_in_rescue` | `true` for species small rescues see often. These are preselected in the setup wizard |
| `recurring` | Default recurring care added to each new animal of this species (vaccines, fecal tests, nail trims) |
| `traits[].key` | Kebab-case, unique within the species |
| `traits[].kind` | `gene` for morph species, `locality` for locality species, `breed` for breed species |
| `traits[].inheritance` | Genes only: `recessive`, `codominant` (incomplete dominant, has a "super" form), `dominant`, or `polygenic` (line-bred). Omit for localities and breeds |
| `traits[].aliases` | Optional comma-separated alternate names, for search |

## Writing care data

- Use mainstream, current husbandry consensus. When sources disagree, give the conservative middle.
- Leave a field empty (`""` or `0`) rather than guess.
- `care_notes` should cover what rescue volunteers most often get wrong with this species, not a full care sheet.
