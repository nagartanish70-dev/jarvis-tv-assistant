package local.mitv.voice;
import android.hardware.usb.*;
import android.util.Log;
import java.io.*;
import java.nio.ByteBuffer;
final class Jlab implements AutoCloseable {

 private static native int transfer(int fd,ByteBuffer storage,short[] out,boolean init,int width);
 private final ByteBuffer storage=ByteBuffer.allocateDirect(24576);
 private UsbDeviceConnection c;
 private UsbInterface mic;
 private boolean claimed;
 private final int width;
 private static boolean ab13(UsbDevice d){return d.getVendorId()==31 && d.getProductId()==2849;}
 static UsbDevice find(UsbManager m){
  for(UsbDevice d:m.getDeviceList().values()) if(ab13(d)||(d.getVendorId()==13908 && d.getProductId()==19029))return d;
  return null;
 }
 Jlab(UsbManager m,UsbDevice d) throws IOException{
  System.loadLibrary("jlab");
  if(d==null||!m.hasPermission(d))throw new IOException("No USB permission");
  width=ab13(d)?208:32;
  for(int i=0;i<d.getInterfaceCount();i++){
   UsbInterface a=d.getInterface(i);
   if(a.getId()==2 && a.getAlternateSetting()==1 && a.getInterfaceClass()==1 && a.getEndpointCount()==1 &&
      a.getEndpoint(0).getAddress()==131 && a.getEndpoint(0).getMaxPacketSize()==width && a.getEndpoint(0).getType()==1) mic=a;
  }
  if(mic==null) throw new IOException("No matching mic");
  c=m.openDevice(d);
  if(c==null)throw new IOException("open failed");
  try{
   if(!(claimed=c.claimInterface(mic,true))) throw new IOException("claim failed");
   if(!c.setInterface(mic)) throw new IOException("alt failed");
   int rc=transfer(c.getFileDescriptor(),storage,new short[1664],true,width);
   if(rc<0)throw new IOException("submit "+rc);
  }catch(IOException|RuntimeException|LinkageError e){close();throw e;}
 }
 int read(short[] dst)throws IOException{
  int n=transfer(c.getFileDescriptor(),storage,dst,false,width);
  if(n<0)throw new IOException("reap "+n);
  return n;
 }
 // 48 kHz mono to 16 kHz. Preserve filter history and phase across USB packets.
 private static final float[] taps=new float[33];
 static {
  double total=0;
  for(int i=0;i<taps.length;i++){
   int k=i-16;
   double v=(k==0?0.285:Math.sin(Math.PI*0.285*k)/(Math.PI*k))*(0.54-0.46*Math.cos(2*Math.PI*i/32));
   taps[i]=(float)v;total+=v;
  }
  for(int i=0;i<taps.length;i++)taps[i]/=total;
 }
 private final short[] history=new short[33];
 private int pos,phase;
 private int decimate(short[] pcm,int n){
  int out=0;
  for(int i=0;i<n;i++){
   history[pos++]=pcm[i];if(pos==33)pos=0;
   if(++phase==3){
    phase=0;float sum=0;int j=pos;
    for(float tap:taps){sum+=tap*history[j++];if(j==33)j=0;}
    pcm[out++]=(short)Math.max(-32768,Math.min(32767,sum));
   }
  }
  return out;
 }
 // Drain USB independently of inference. Keep at most five seconds of live PCM in RAM.
 private final short[] ring=new short[80000];
 private int head,size;
 private long dropped;
 private float prev,hp,peakHold=3000;
 private long meterStart;
 private int meterN,meterPeak;
 private double squares;
 private void condition(short[] a,int n){
  boolean meter=Log.isLoggable("JlabLevel",Log.DEBUG);
  for(int i=0;i<n;i++){
   hp=0.969f*hp+a[i]-prev;
   prev=a[i];
   float peak=Math.abs(hp);
   peakHold=Math.max(peak,peakHold*0.99993f);
   a[i]=(short)(hp*Math.min(6f,23000f/Math.max(1f,peakHold)));
   if(meter){meterPeak=Math.max(meterPeak,(int)peak);squares+=hp*hp;}
  }
  if(meter){
   meterN+=n;
   long now=android.os.SystemClock.elapsedRealtime();
   if(now-meterStart>=2000){
    if(meterStart!=0)Log.d("JlabLevel","samples="+meterN+" ms="+(now-meterStart)+" peak="+meterPeak+" rms="+(int)Math.sqrt(squares/meterN)+" dropped="+dropped);
    meterStart=now;meterN=meterPeak=0;squares=0;dropped=0;
   }
  }
 }
 private volatile boolean stopping;
 private volatile IOException error;
 private Thread pump;
 void start(){
  pump=new Thread(()->{
   short[] packet=new short[1664];
   try{
    android.os.Process.setThreadPriority(android.os.Process.THREAD_PRIORITY_AUDIO);
    while(!stopping){
     int n=read(packet);
     if(width==208)n=decimate(packet,n);
     if(n==0){android.os.SystemClock.sleep(5);continue;}
     synchronized(ring){
      int skip=Math.max(0,size+n-ring.length);
      dropped+=skip;
      head=(head+skip)%ring.length; size-=skip;
      int tail=(head+size)%ring.length,part=Math.min(n,ring.length-tail);
      System.arraycopy(packet,0,ring,tail,part);
      System.arraycopy(packet,part,ring,0,n-part);
      size+=n;
     }
    }
   }catch(IOException e){error=e;}
  },"JarvisUsbCapture");
  pump.start();
 }
 void discardPending(){
  synchronized(ring){head=size=0;}
 }
 int poll(short[] dst)throws IOException{
  if(error!=null) throw error;
  synchronized(ring){
   int n=Math.min(size,dst.length),part=Math.min(n,ring.length-head);
   System.arraycopy(ring,head,dst,0,part);
   System.arraycopy(ring,0,dst,part,n-part);
   head=(head+n)%ring.length; size-=n;
   if(n>0)condition(dst,n);
   return n;
  }
 }
 public void close(){
  stopping=true;
  boolean interrupted=Thread.interrupted();
  while(pump!=null && pump.isAlive())try{pump.join();}catch(InterruptedException e){interrupted=true;}
  if(interrupted)Thread.currentThread().interrupt();
  if(c==null)return;
  try{if(claimed){c.controlTransfer(1,11,0,2,null,0,500); c.releaseInterface(mic);}}
  finally{c.close();c=null;}
 }
}
