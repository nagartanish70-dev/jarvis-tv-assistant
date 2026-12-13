"""Build the compact English word index. See assets/cmu-license.txt."""
from pathlib import Path
import re
words={}
for line in Path('../mic-evaluation/cmudict.dict').read_text().splitlines():
    w=line.split()[0]
    if not re.fullmatch('[a-z]{7,18}',w):continue
    k=re.sub(r'(.)\1+',r'\1',re.sub('[aeiou]','',w))
    if len(k)>=5:words.setdefault(k,[]).append(w)
Path('spoken_words.txt').write_bytes(('\n'+''.join(k+' '+' '.join(v)+'\n' for k,v in sorted(words.items()) if len(v)<=3)).encode())
