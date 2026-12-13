import numpy as np, onnxruntime as ort, wave,json
s=ort.InferenceSession("ko-model_quantized.onnx")
v=json.load(open('ko-tokenizer.json',encoding='utf8'))['model']['vocab']
for name in ['heart','bella']:
 styles=np.fromfile('ko-af_'+name+'.bin',dtype='float32').reshape(-1,256)
 lines=["həlˈO! Im ʤˈɑɹvɪs. hˌaʊ kæn I hˈɛlp ju tədˈA?", "ðə tˈɛmpɹətʃɚ ɪn dˈɛli ɪz twˈɛnti fˈI̯v dɪɡɹˈiz sˈɛlsiəs.", "nəməstˈeː! mɛ̃ː ɑːpkiː kjɑː mədəd kər səktiː hũː?", "ʈʰiːk hɛ, mɛ̃ː ˈspɑɾɪfI pər ɑːpkɑː ɡɑːnɑː ʧəlɑː rəhiː hũː."]
 with wave.open('../../../Jarvis-'+name+'.wav','wb') as f:
  f.setparams((1,2,24000,0,'NONE',''))
  for l in lines:
   l=l.replace('ũ','ũ').replace('̯','').replace('aʊ','W').replace('tʃ','ʧ')
   ids=[v[c] for c in l]
   x=s.run(None,{'input_ids':np.array([[0,*ids,0]],np.int64),'style':styles[len(ids):len(ids)+1],'speed':np.array([1.0],np.float32)})[0].flatten()
   assert np.isfinite(x).all() and max(abs(x))>.02
   x=x*.80/max(abs(x)); print(name,round(len(x)/24000,2))
   f.writeframes((x*32767).astype('<i2').tobytes()+bytes(20000))
