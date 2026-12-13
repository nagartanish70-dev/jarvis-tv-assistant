exec(open('kopreview.py',encoding='utf-8-sig').read().split('for name in')[0])
import pathlib
out=pathlib.Path('../boot/assets/heart')
out.mkdir(exist_ok=True)
styles=np.fromfile('ko-af_heart.bin',dtype='float32').reshape(-1,256)
for name,line in [('wake-reply','jˈɛs?'),('spotify','plˈAɪŋ ɑn spˈɑɾɪfI.'),('youtube','plˈAɪŋ ɑn jˈu tˌub.'),('music','stˈɑɹɾɪŋ ðə mjˈuzɪk.'),('resume','ɹɪzˈumɪŋ.'),('stopped','stˈɑpt.'),('paused','pˈɔzd.'),('ok','ˌOkˈA.'),('next','skˈɪpɪŋ tə ðə nˈɛkst tɹˈæk.'),('previous','ɡˈOɪŋ bˈæk tə ðə pɹˈiviəs tɹˈæk.'),('hi-ok','ʈʰiːk hɛ.'),('hi-stop','ɹoːk dɪjɑː.')]:
 ids=[v[c] for c in line]
 x=s.run(None,{'input_ids':np.array([[0,*ids,0]],np.int64),'style':styles[len(ids):len(ids)+1],'speed':np.array([1.0],np.float32)})[0].flatten()
 assert max(abs(x))>.02
 with wave.open(str(out/(name+'.wav')),'wb') as f:
  f.setparams((1,2,24000,0,'NONE',''))
  f.writeframes((x*26000/max(abs(x))).astype('<i2').tobytes())
 print(name,len(x))
