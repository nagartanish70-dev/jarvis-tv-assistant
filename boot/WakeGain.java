package local.mitv.voice;

// Wake path only, after USB filtering. Level in signed 16-bit PCM units.
final class WakeGain {
    private float floor=6, gain=1;
    boolean audible(float[] frame){
        float energy=0;
        for(float v:frame)energy+=v*v;
        // A slightly higher gate in continuous background noise keeps the
        // keyword recognizer from running constantly in a noisy room.
        float cutoff=Math.max(61.44f,Math.min(97f,1.35f*floor*gain));
        return energy>frame.length*(cutoff/32768f)*(cutoff/32768f);
    }
    void apply(short[] samples,int count){
        for(int start=0;start<count;start+=320){
            int end=Math.min(count,start+320);
            long energy=0;int peak=0;
            for(int i=start;i<end;i++){
                int v=samples[i];
                energy+=(long)v*v;peak=Math.max(peak,Math.abs(v));
            }
            float rms=(float)Math.sqrt((double)energy/(end-start));
            float duration=(end-start)/320f;
            // Follow pauses faster than speech. Limit the influence of loud bursts.
            float target=Math.max(3,Math.min(100,rms));
            floor+=(target-floor)*duration*(target<floor?.18f:.008f);
            float safe=Math.min(8f,68f/floor);
            float wanted=Math.max(1f,Math.min(safe,620f/Math.max(1f,rms)));
            gain+=(wanted-gain)*Math.min(1f, duration*(wanted<gain?.95f:.5f));
            gain=Math.max(1f,Math.min(gain,26000f/Math.max(1,peak)));
            if(gain>1.01f)for(int i=start;i<end;i++)samples[i]=(short)(samples[i]*gain);
        }
    }
}
