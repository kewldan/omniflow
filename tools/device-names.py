#!/usr/bin/env python3
"""Builds the table that turns a reported device model into its retail name.

Android clients report the build's model code — "SM-S938B", "23122PCD1G" —
and Google publishes what each code is sold as. This reduces that list to the
rows a customer's device list can use and writes them where the API embeds
them:

    curl -o supported_devices.csv \\
        https://storage.googleapis.com/play_public/supported_devices.csv
    python3 tools/device-names.py supported_devices.csv internal/devicenames/play.tsv.gz

The output is `model<TAB>brand<TAB>name`, lower-cased model first, one row per
brand that sells the model under a name of its own. A row is left out when the
list has no real name for the model (the name repeats the code) or when one
code carries more than four names, which is a white-label board, not a model.
Run it again to pick up devices released since; the result is deterministic.
"""

import collections
import csv
import gzip
import io
import pathlib
import sys

# A code sold under more names than this is not one device.
MAX_NAMES = 4


def real_name(name: str, model: str) -> bool:
    """Whether `name` says more than the code it is listed against."""
    plain, code = name.lower(), model.lower()
    return (
        plain != code
        and plain.replace(" ", "") != code.replace(" ", "")
        and not plain.endswith(code)
    )


def build(source: pathlib.Path) -> list[str]:
    text = source.read_bytes().decode("utf-16")
    by_model: dict[str, list[tuple[str, str]]] = collections.defaultdict(list)
    for row in list(csv.reader(io.StringIO(text)))[1:]:
        if len(row) < 4:
            continue
        brand, name, _, model = (" ".join(cell.split()) for cell in row[:4])
        if brand and name and model and "\t" not in brand + name + model:
            by_model[model.lower()].append((brand, name))

    rows: list[str] = []
    for model, listed in by_model.items():
        named = [(brand, name) for brand, name in listed if real_name(name, model)]
        if not named or len({name for _, name in named}) > MAX_NAMES:
            continue
        # One row per brand: the name that brand lists most, the shorter on a tie.
        brands: dict[str, collections.Counter[str]] = collections.defaultdict(collections.Counter)
        spelling: dict[str, str] = {}
        for brand, name in named:
            brands[brand.lower()][name] += 1
            spelling.setdefault(brand.lower(), brand)
        chosen: dict[str, str] = {}
        for key, names in brands.items():
            # A name in Chinese characters only is the domestic listing of a
            # model that has a Latin name elsewhere, or is not sold elsewhere.
            latin = [item for item in names.items() if item[0].isascii()]
            if latin:
                chosen[key] = sorted(latin, key=lambda item: (-item[1], len(item[0]), item[0]))[0][0]
        if not chosen:
            continue
        # Sister brands often list one phone under one name; that is one row.
        if len(set(chosen.values())) == 1:
            first = sorted(chosen)[0]
            rows.append(f"{model}\t{spelling[first]}\t{chosen[first]}")
            continue
        ordered = sorted(chosen, key=lambda key: (-sum(brands[key].values()), key))
        rows.extend(f"{model}\t{spelling[key]}\t{chosen[key]}" for key in ordered)
    return sorted(rows)


def main() -> None:
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    rows = build(pathlib.Path(sys.argv[1]))
    data = ("\n".join(rows) + "\n").encode()
    # No name and no time in the header, so the same list gives the same bytes.
    buffer = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=buffer, compresslevel=9, mtime=0) as out:
        out.write(data)
    pathlib.Path(sys.argv[2]).write_bytes(buffer.getvalue())
    print(f"{len(rows)} rows, {len(buffer.getvalue())} bytes")


if __name__ == "__main__":
    main()
