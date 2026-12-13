import sherpa_onnx as s,glob,wave,array,pathlib
base=glob.glob('vits-piper-en*int8/')[0]
cfg=s.OfflineTtsConfig(model=s.OfflineTtsModelConfig(vits=s.OfflineTtsVitsModelConfig(model=glob.glob(base+'*.onnx')[0],tokens=base+'tokens.txt',data_dir=base+'espeak-ng-data'),num_threads=3))
t=s.OfflineTts(cfg)
dest=pathlib.Path('../boot/assets/announcements')
dest.mkdir(exist_ok=True)
for name,text in [('wake-reply','Yes?'),('spotify','Playing on Spotify.'),('youtube','Playing on YouTube.'),('music','Starting the music.'),('resume','Resuming.')]:
 a=t.generate(text,sid=0,speed=1.0)
 assert len(a.samples)>4000
 with wave.open(str(dest/(name+'.wav')),'wb') as f:
  f.setparams((1,2,a.sample_rate,0,'NONE',''));f.writeframes(array.array('h',[int(30000*max(-1,min(1,v))) for v in a.samples]).tobytes())
 print(name,round(len(a.samples)/a.sample_rate,2))
