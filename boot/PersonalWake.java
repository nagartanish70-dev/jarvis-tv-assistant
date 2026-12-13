package local.mitv.voice;

import java.io.*;
import java.util.Arrays;

// Local, speaker-specific fallback. Only compressed spectral shapes are persisted.
final class PersonalWake {
    static final int HOP=320, BANDS=24, DIM=12;
    private static final int[] EDGES=new int[BANDS+2];
    private static final float[] WIN=new float[400], COS=new float[256], SIN=new float[256];
    private static final float[][] DCT=new float[DIM][BANDS];
    static {
        for(int i=0;i<WIN.length;i++) WIN[i]=(float)(.54-.46*Math.cos(2*Math.PI*i/399));
        for(int i=0;i<256;i++){
            COS[i]=(float)Math.cos(Math.PI*i/256);
            SIN[i]=(float)Math.sin(Math.PI*i/256);
        }
        for(int i=0;i<EDGES.length;i++) EDGES[i]=(int)Math.round((800*Math.pow(10,i/25.0)-700)/31.25);
        for(int j=0;j<DIM;j++)for(int k=0;k<BANDS;k++)
            DCT[j][k]=(float)Math.cos(Math.PI*(j+1)*(k+.5)/BANDS);
    }
    static final class Pattern {
        final float[][] v;
        Pattern(int n){v=new float[n][DIM];}
    }
    private final float[] re=new float[512],im=new float[512],bands=new float[BANDS];
    private void features(short[] x,int at,float[] dst){
        Arrays.fill(im,0);
        for(int i=0;i<512;i++){
            int j=Integer.reverse(i)>>>23;
            re[j]=i<400?(x[at+i]-.96f*x[at+Math.max(i-1,0)])*WIN[i]:0;
        }
        for(int half=1;half<512;half*=2)for(int start=0;start<512;start+=2*half)
            for(int k=0;k<half;k++){
                int a=start+k,b=a+half,t=k*256/half;
                float u=COS[t]*re[b]+SIN[t]*im[b],v=COS[t]*im[b]-SIN[t]*re[b];
                re[b]=re[a]-u;im[b]=im[a]-v;re[a]+=u;im[a]+=v;
            }
        float peak=0;
        for(int k=0;k<BANDS;k++){
            int lo=EDGES[k],mid=EDGES[k+1],hi=EDGES[k+2];
            float sum=0;
            for(int i=lo;i<hi;i++)sum+=(re[i]*re[i]+im[i]*im[i])*(i<mid?(float)(i-lo)/(mid-lo):(float)(hi-i)/(hi-mid));
            bands[k]=sum;peak=Math.max(peak,sum);
        }
        for(int k=0;k<BANDS;k++) bands[k]=(float)Math.log(1+bands[k]+peak*.0001f);
        float norm=0;
        for(int j=0;j<DIM;j++){
            float f=0;
            for(int k=0;k<BANDS;k++)f+=bands[k]*DCT[j][k];
            dst[j]=f*(j==0?.55f:1f);norm+=dst[j]*dst[j];
        }
        float scale=(float)(1/Math.sqrt(norm+1e-6));
        for(int j=0;j<DIM;j++)dst[j]*=scale;
    }
    static int level(short[] x,int start){
        long power=0;
        for(int j=start;j<start+HOP;j++)power+=(long)x[j]*x[j];
        return (int)Math.sqrt(power/HOP);
    }
    Pattern extract(short[] clip,int used){
        int frames=used/HOP,peak=0;
        int[] e=new int[frames];
        for(int i=0;i<frames;i++){e[i]=level(clip,i*HOP);peak=Math.max(peak,e[i]);}
        if(peak<170)return null;
        int first=-1,last=0,spoken=0;
        for(int i=0;i<frames;i++)if(e[i]>=Math.max(74,peak/22)){
            if(first<0)first=i;
            last=i;spoken++;
        }
        if(spoken<9||last-first<13||last-first>96)return null;
        int end=Math.min(last+2,frames-1);
        Pattern p=new Pattern(end-first);
        for(int i=0;i<p.v.length;i++)features(clip,(first+i)*HOP,p.v[i]);
        return p;
    }
    static float distance(Pattern a,Pattern b){
        int n=a.v.length,m=b.v.length;
        if(n>m*1.8||m>n*1.8)return 1;
        float[] prev=new float[m+1],curr=new float[m+1];
        Arrays.fill(prev,1000);prev[0]=0;
        for(int i=1;i<=n;i++){
            Arrays.fill(curr,1000);
            for(int j=1;j<=m;j++){
                if(Math.abs((float)i/n-(float)j/m)>.26f)continue;
                float cost=0;
                for(int k=0;k<DIM;k++){float d=a.v[i-1][k]-b.v[j-1][k];cost+=d*d;}
                curr[j]=Math.min(prev[j-1]+cost,Math.min(prev[j],curr[j-1])+cost*.5f+.045f);
            }
            float[] swap=prev;prev=curr;curr=swap;
        }
        return prev[m]/(m+n);
    }
    private Pattern[] refs;
    private float limit;
    private final File file;
    PersonalWake(File dir){this(dir,"wake-shapes-v1");}
    PersonalWake(File dir,String filename){file=new File(dir,filename);load();}
    private void load(){
        if(!file.isFile())return;
        try(DataInputStream in=new DataInputStream(new BufferedInputStream(new FileInputStream(file)))){
            int count=in.readInt();if(count<2||count>4)return;
            Pattern[] patterns=new Pattern[count];
            float threshold=in.readFloat();
            if(!(threshold>0&&threshold<=.45f))return;
            for(int i=0;i<count;i++){
                int n=in.readInt();if(n<10||n>105)return;
                patterns[i]=new Pattern(n);
                for(float[] row:patterns[i].v)for(int k=0;k<DIM;k++)row[k]=in.readByte()/127f;
            }
            refs=patterns;limit=threshold;
        }catch(IOException ignored){}
    }
    int train(Pattern[] samples)throws IOException{
        if(refs!=null){
            Pattern[] combined=new Pattern[samples.length+refs.length];
            System.arraycopy(samples,0,combined,0,samples.length);
            System.arraycopy(refs,0,combined,samples.length,refs.length);
            samples=combined;
        }
        Pattern[] kept=new Pattern[samples.length];int n=0;float worst=0;
        for(Pattern a:samples)if(a!=null){
            float best=1;
            for(Pattern b:samples)if(b!=null&&a!=b)best=Math.min(best,distance(a,b));
            if(best<.31f && n<4){kept[n++]=a;worst=Math.max(worst,best);}
        }
        if(n<2)return 0;
        float threshold=Math.min(.285f,Math.max(.125f,worst*1.22f+.025f));
        File temp=new File(file.getPath()+".new");
        try(DataOutputStream out=new DataOutputStream(new BufferedOutputStream(new FileOutputStream(temp)))){
            out.writeInt(n);out.writeFloat(threshold);
            for(int i=0;i<n;i++){
                out.writeInt(kept[i].v.length);
                for(float[] row:kept[i].v)for(float v:row)out.writeByte(Math.round(v*127));
            }
        }
        java.nio.file.Files.move(temp.toPath(),file.toPath(),java.nio.file.StandardCopyOption.ATOMIC_MOVE,java.nio.file.StandardCopyOption.REPLACE_EXISTING);
        refs=Arrays.copyOf(kept,n);limit=threshold;return n;
    }
    float score(Pattern p){
        float best=1,second=1;
        for(Pattern ref:refs){
            float d=distance(p,ref);
            if(d<best){second=best;best=d;}else second=Math.min(d,second);
        }
        return best*.7f+second*.3f;
    }
    float threshold(){return limit;}
    private final short[] live=new short[HOP*108];
    private int used,quiet;
    private boolean talking;
    void reset(){talking=false;used=quiet=0;Arrays.fill(live,(short)0);}
    boolean accept(short[] input,int count,PersonalWake extra){
        if(refs==null && extra.refs==null)return false;
        Pattern p=segment(input,count);
        return matches(p)||extra.matches(p);
    }
    boolean matches(Pattern p){
        if(refs==null)return false;
        if(p==null)return false;
        float cost=score(p);
        float threshold=file.getName().equals("wake-soft-v1")
                ?Math.min(.25f,Math.max(.14f,limit+.01f))
                :Math.min(.29f,Math.max(.19f,limit+.018f));
        return cost<=threshold;
    }
    Pattern segment(short[] input,int count){
        for(int i=0;i<count;i++){
            live[used++]=input[i];
            if(used%HOP!=0)continue;
            int rms=level(live,used-HOP);
            if(!talking && rms<93){
                // Retain 180 ms before the louder vowel, including the breathy H.
                if(used>=HOP*10){
                    System.arraycopy(live,HOP,live,0,HOP*9);used-=HOP;
                }
                continue;
            }
            talking=true;
            quiet=rms<75?quiet+1:0;
            if(quiet>=9||used==live.length){
                Pattern p=extract(live,used);reset();
                if(p!=null)return p;
            }
        }
        return null;
    }
}
