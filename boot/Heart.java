package local.mitv.voice;
import ai.onnxruntime.*;
import com.sun.jna.*;
import com.sun.jna.ptr.PointerByReference;
import android.content.Context;
import android.util.Log;
import java.io.*;
import java.nio.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.regex.*;
import org.json.JSONObject;

// All native calls are serialized by the speech worker.
final class Heart implements AutoCloseable {
    public interface Speak extends Library {
        int espeak_Initialize(int output,int buffer,String path,int options);
        int espeak_SetVoiceByName(String name);
        Pointer espeak_TextToPhonemes(PointerByReference text,int mode,int ipa);
    }
    private final Speak speak;
    private final JSONObject vocab;
    private final OrtSession session;
    private final OrtEnvironment env;
    private final File styles;
    private static final Pattern RUN=Pattern.compile("[\\u0900-\\u097f]+(?:[ \\t]+[\\u0900-\\u097f]+)*|[^\\u0900-\\u097f]+");
    Heart(Context context)throws Exception{
        File dir=context.getExternalFilesDir(null);
        styles=new File(dir,"ko-af_heart.bin");
        if(styles.length()!=522240)throw new IOException("Heart voice missing");
        byte[] json=java.nio.file.Files.readAllBytes(new File(dir,"ko-tokenizer.json").toPath());
        vocab=new JSONObject(new String(json,StandardCharsets.UTF_8)).getJSONObject("model").getJSONObject("vocab");
        Log.i("MiVoice","Heart phonemizer starting");
        speak=Native.load("sherpa-onnx-jni",Speak.class);
        if(speak.espeak_Initialize(2,0,new File(dir,"amy-voice/model").getAbsolutePath(),0x8000)<=0)
            throw new IOException("phonemizer unavailable");
        env=OrtEnvironment.getEnvironment();
        try(OrtSession.SessionOptions opts=new OrtSession.SessionOptions()){
            opts.setOptimizationLevel(OrtSession.SessionOptions.OptLevel.NO_OPT);
            opts.setCPUArenaAllocator(false);
            opts.setMemoryPatternOptimization(false);
            opts.setIntraOpNumThreads(3);
            opts.setInterOpNumThreads(1);
            opts.addConfigEntry("session.intra_op.allow_spinning","0");
            opts.addConfigEntry("session.disable_prepacking","1");
            session=env.createSession(new File(dir,"heart.ort").getAbsolutePath(),opts);
        }
    }
    private String phones(String line)throws IOException{
        StringBuilder ipa=new StringBuilder();
        Matcher m=RUN.matcher(line.replace('।','.'));
        while(m.find()){
            String part=m.group().trim();
            if(part.isEmpty())continue;
            boolean hi=part.charAt(0)>=0x900 && part.charAt(0)<=0x97f;
            if(speak.espeak_SetVoiceByName(hi?"hi":"en-us")!=0)throw new IOException("Voice language unavailable");
            byte[] bytes=part.getBytes(StandardCharsets.UTF_8);
            try(Memory mem=new Memory(bytes.length+1)){
                mem.write(0,bytes,0,bytes.length);mem.setByte(bytes.length,(byte)0);
                PointerByReference ref=new PointerByReference(mem);
                for(int j=0;j<64 && ref.getValue()!=null;j++){
                    long pos=Pointer.nativeValue(ref.getValue());
                    Pointer p=speak.espeak_TextToPhonemes(ref,1,2);
                    if(p==null)break;
                    String ph=p.getString(0,"UTF-8").replaceAll("\\([a-z-]+\\)","").replace("tʃ","ʧ").replace("dʒ","ʤ");
                    if(!hi)ph=ph.replace("eɪ","A").replace("aɪ","I").replace("oʊ","O").replace("aʊ","W").replace("ɔɪ","Y").replace("ɜː","ɜɹ").replace("ɹ̩","ɚ").replace("ː","");
                    if(!ph.trim().isEmpty())ipa.append(' ').append(ph.trim());
                    if(pos==Pointer.nativeValue(ref.getValue()))break;
                }
            }
            char end=part.charAt(part.length()-1);
            if(".!?;,:".indexOf(end)>=0)ipa.append(end);
        }
        return ipa.toString().trim().replaceAll(" +"," ");
    }
    private OrtSession.RunOptions running;
    synchronized void cancel(){
        if(running!=null)try{running.setTerminate(true);}catch(OrtException ignored){}
    }
    private float[] run(String phrase,java.util.function.BooleanSupplier cancelled)throws Exception{
        long[] seq=new long[phrase.length()+2];int n=0;
        for(int j=0;j<phrase.length();j++){
            int id=vocab.optInt(phrase.substring(j,j+1),-1);
            if(id>0)seq[++n]=id;
        }
        if(n==0)return new float[0];
        byte[] raw=new byte[1024];
        try(RandomAccessFile f=new RandomAccessFile(styles,"r")){
            f.seek(n*1024L);f.readFully(raw);
        }
        float[][] style=new float[1][256];
        ByteBuffer.wrap(raw).order(ByteOrder.LITTLE_ENDIAN).asFloatBuffer().get(style[0]);
        try(OnnxTensor ids=OnnxTensor.createTensor(env,new long[][]{Arrays.copyOf(seq,n+2)});
            OnnxTensor voice=OnnxTensor.createTensor(env,style);
            OnnxTensor speed=OnnxTensor.createTensor(env,new float[]{1f})){
            Map<String,OnnxTensor> in=new HashMap<>();
            in.put("input_ids",ids);in.put("style",voice);in.put("speed",speed);
            try(OrtSession.RunOptions options=new OrtSession.RunOptions()){
                synchronized(this){
                    if(cancelled.getAsBoolean())throw new InterruptedIOException();
                    running=options;
                }
                try(OrtSession.Result result=session.run(in,options)){
                FloatBuffer b=((OnnxTensor)result.get(0)).getFloatBuffer();
                float[] out=new float[b.remaining()];b.get(out);return out;
                }finally{synchronized(this){running=null;}}
            }
        }
    }
    void save(String text,File file,java.util.function.BooleanSupplier cancelled)throws Exception{
        long start=android.os.SystemClock.elapsedRealtime();
        String ph=phones(text);
        Log.i("MiVoice","Heart processing "+ph.length()+" phoneme characters");
        int size=0;
        try(RandomAccessFile out=new RandomAccessFile(file,"rw")){
            out.seek(44);
            while(!ph.isEmpty()){
                int end=ph.length();
                if(end>38){end=ph.lastIndexOf(' ',38);if(end<12)end=38;}
                float[] audio=run(ph.substring(0,end),cancelled);
                ph=ph.substring(end).trim();
                float peak=0;
                for(float v:audio)peak=Math.max(peak,Math.abs(v));
                if(!(peak>.01f) || Float.isInfinite(peak))throw new IOException("Silent output");
                ByteBuffer pcm=ByteBuffer.allocate(audio.length*2).order(ByteOrder.LITTLE_ENDIAN);
                for(float v:audio)pcm.putShort((short)(v*26000f/peak));
                out.write(pcm.array());size+=pcm.capacity();
            }
            if(size<4000)throw new IOException("Empty audio");
            ByteBuffer h=ByteBuffer.allocate(44).order(ByteOrder.LITTLE_ENDIAN);
            h.putInt(0x46464952).putInt(36+size).putInt(0x45564157).putInt(0x20746d66).putInt(16).putShort((short)1).putShort((short)1).putInt(24000).putInt(48000).putShort((short)2).putShort((short)16).putInt(0x61746164).putInt(size);
            out.seek(0);out.write(h.array());
        }
        Log.i("MiVoice","Heart generated "+size+" bytes in "+(android.os.SystemClock.elapsedRealtime()-start)+" ms");
    }
    public void close()throws Exception{session.close();}
}
