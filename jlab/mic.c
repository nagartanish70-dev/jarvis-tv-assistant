#include <jni.h>
extern int ioctl(int, unsigned, ...);
extern int *__errno(void);
#define N 16
#define Q 6
struct transfer {
 unsigned char type, ep; int status; unsigned flags; void *buffer;
 int length, actual, start, packets, errors; unsigned sig; void *context;
 struct { unsigned length, actual; int status; } pkt[N];
 unsigned char data[208*N];
};
_Static_assert(__builtin_offsetof(struct transfer,pkt)==44,"abi");
static int submit(int fd, struct transfer *u,int width){
 u->type=0; u->ep=131; u->flags=2; u->buffer=u->data;
 u->length=width*N; u->packets=N;
 for(int i=0;i<N;i++) u->pkt[i].length=width;
 return ioctl(fd,0x802c550aU,u)<0 ? -*__errno() : 0;
}
JNIEXPORT jint JNICALL Java_local_mitv_voice_Jlab_transfer(JNIEnv *env,jclass cls,jint fd,jobject storage,jshortArray out,jboolean init,jint width){
 if(width!=32 && width!=208)return -1002;
 struct transfer *base=(*env)->GetDirectBufferAddress(env,storage),*u=0;
 if(!base||(*env)->GetDirectBufferCapacity(env,storage)<sizeof(*base)*Q || (*env)->GetArrayLength(env,out)<width*N/2) return -1000;
 if(init){
  for(int i=0;i<Q;i++){int r=submit(fd,base+i,width);if(r<0)return r;}
  return 0;
 }
 if(ioctl(fd,0x4004550dU,&u)<0){int e=*__errno();return e==11?0:-e;}
 if(u<base||u>=base+Q)return -1001;
 if(u->status<0)return u->status;
 int count=0;short data[104*N];
 for(int i=0;i<N;i++){
  if(u->pkt[i].status || u->pkt[i].actual>width)continue;
  for(int k=0;k+1<u->pkt[i].actual;k+=2){
   unsigned char *p=u->data+i*width+k; data[count++]=p[0]|(p[1]<<8);
  }
 }
 int r=submit(fd,u,width); if(r<0)return r;
 if(count)(*env)->SetShortArrayRegion(env,out,0,count,data);
 return count;
}
