"""Export label anchors from an installed Project Zomboid map, without running Lua."""

import argparse
import json
import math
from pathlib import Path
import re
import xml.etree.ElementTree as ET


ANNOTATION = re.compile(
    r'addUntranslatedText\("([^"]+)",\s*"([^"]+)",\s*(-?[\d.]+),\s*(-?[\d.]+)\)'
)


def place_labels(map_dir, translations):
    lua = (map_dir / "worldmap-annotations.lua").read_text(encoding="utf-8-sig")
    for label, style, x, y in ANNOTATION.findall(lua):
        if label.startswith("MapLabel_") and label not in translations:
            continue
        name = re.sub(r"<br\s*/?>", " ", translations.get(label, label)).strip()
        if name:
            yield {"name": name, "x": float(x), "y": float(y),
                   "kind": "town" if style == "text-town" else "place"}


def street_labels(map_dir):
    for street in ET.parse(map_dir / "streets.xml").getroot().findall("street"):
        name = street.get("name", "").strip()
        if not name:
            continue
        points = [(float(p.attrib["x"]), float(p.attrib["y"])) for p in street.findall("./points/point")]
        # Place anchors on straight segments. Repeat on long roads so the label
        # can still be found when the player pans away from the midpoint.
        segments = []
        for start, end in zip(points, points[1:]):
            dx, dy = end[0] - start[0], end[1] - start[1]
            length = math.hypot(dx, dy)
            if length >= 24:
                segments.append((start, dx, dy, length))
        if not segments:
            continue
        longest = max(segments, key=lambda segment: segment[3])
        for segment in segments:
            start, dx, dy, length = segment
            if length < 120 and segment != longest:
                continue
            count = max(1, math.ceil(length / 240))
            angle = (math.atan2(dy, dx) + math.pi / 2) % math.pi - math.pi / 2
            for index in range(count):
                fraction = (index + 0.5) / count
                yield {"name": name, "x": round(start[0] + dx * fraction, 1),
                       "y": round(start[1] + dy * fraction, 1), "kind": "road", "angle": round(angle, 4)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("map_dir", type=Path)
    parser.add_argument("translations", type=Path, help="MapLabel.json for the desired language")
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    translations = json.loads(args.translations.read_text(encoding="utf-8-sig"))
    places = sorted(place_labels(args.map_dir, translations), key=lambda label: label["kind"] != "town")
    labels = [*places, *street_labels(args.map_dir)]
    args.output.write_text(json.dumps(labels, ensure_ascii=False, separators=(",", ":"), allow_nan=False),
                           encoding="utf-8")


if __name__ == "__main__":
    main()
