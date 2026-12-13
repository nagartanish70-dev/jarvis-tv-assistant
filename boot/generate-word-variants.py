"""Generate query variants from the Princeton WordNet 3.0 data archive."""
import argparse
from collections import defaultdict
from pathlib import Path
import re
from zipfile import ZipFile


def build(archive, destination):
    nodes, frequency = {}, defaultdict(int)
    kinds = dict(n='noun', v='verb', a='adj')
    with ZipFile(archive) as source:
        for row in source.read('wordnet/index.sense').decode().splitlines():
            name, _, _, count = row.split()
            frequency[name.split('%')[0]] += int(count)
        for kind, name in kinds.items():
            for row in source.read('wordnet/data.' + name).decode().splitlines():
                if not row[:1].isdigit():
                    continue
                fields = row.split('|', 1)[0].split()
                count = int(fields[3], 16)
                end = 4 + 2 * count
                pointers = fields[end + 1:end + 1 + 4 * int(fields[end])]
                forms = fields[4:end:2]
                nodes[kind, fields[0]] = (forms, list(zip(*(iter(pointers),) * 4)))
        license_text = source.read('wordnet/LICENSE')
    variants = defaultdict(dict)
    for (kind, _), (words, pointers) in nodes.items():
        for arrow, offset, target_kind, index in pointers:
            if arrow != '+' or (target_kind, offset) not in nodes:
                continue
            index = int(index, 16)
            origin, target = (index >> 8) - 1, (index & 255) - 1
            if origin < 0 or target < 0:
                continue
            old = words[origin].lower()
            new = nodes[target_kind, offset][0][target].lower()
            if old != new and all(re.fullmatch('[a-z]{3,24}', x) for x in (old, new)):
                delta = 60 if kind in 'av' and target_kind == 'n' else 0
                variants[old][new] = max(variants[old].get(new, 0), frequency[new] + delta)
    with (destination / 'word-variants.tsv').open('w', encoding='utf-8', newline='\n') as output:
        for old in sorted(variants):
            if frequency[old] == 0:
                continue
            ranked = sorted(variants[old], key=lambda new: (-variants[old][new], new))
            output.write('\t'.join([old, *ranked[:2]]) + '\n')
    (destination / 'WORDNET-LICENSE.txt').write_bytes(license_text)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('archive', type=Path)
    parser.add_argument('destination', type=Path)
    args = parser.parse_args()
    build(args.archive, args.destination)
