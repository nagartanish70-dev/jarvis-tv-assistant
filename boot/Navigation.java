package local.mitv.voice;
import android.accessibilityservice.AccessibilityService;
import android.view.View;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;
public class Navigation extends AccessibilityService {
 static volatile Navigation current;
 protected void onServiceConnected(){current=this;}
 public void onDestroy(){if(current==this)current=null;super.onDestroy();}
 public void onAccessibilityEvent(AccessibilityEvent ignored){}
 public void onInterrupt(){}
 boolean move(String action){
  if(action.equals("back"))return performGlobalAction(GLOBAL_ACTION_BACK);
  if(action.equals("sleep"))return performGlobalAction(GLOBAL_ACTION_LOCK_SCREEN);
  AccessibilityNodeInfo root=getRootInActiveWindow();if(root==null)return false;
  AccessibilityNodeInfo focus=root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
  if(focus==null)focus=root.findFocus(AccessibilityNodeInfo.FOCUS_ACCESSIBILITY);
  if(action.equals("select")){
    for(int i=0;focus!=null && i<8;i++){if(focus.isClickable()&&focus.performAction(AccessibilityNodeInfo.ACTION_CLICK))return true;focus=focus.getParent();}
    return false;
  }
  int direction=action.equals("left")?View.FOCUS_LEFT:action.equals("right")?View.FOCUS_RIGHT:action.equals("up")?View.FOCUS_UP:action.equals("down")?View.FOCUS_DOWN:0;
  if(direction==0)return false;
  AccessibilityNodeInfo to=(focus==null?root:focus).focusSearch(direction);
  return to!=null&&to.performAction(AccessibilityNodeInfo.ACTION_FOCUS);
 }
 static String clean(CharSequence x){
  if(x==null)return "";
  return java.text.Normalizer.normalize(x.toString(),java.text.Normalizer.Form.NFD).toLowerCase(java.util.Locale.ROOT).replaceAll("\\p{M}","").replaceAll("[^\\p{L}\\p{N}]+"," ").trim();
 }
 enum SongSelection { WAITING, SPOTIFY_READY, FILTERED, PLAYED, AD }
 enum SpotifyScreen { UNAVAILABLE, NORMAL, AD }
 private AccessibilityNodeInfo spotifyRoot(){
  AccessibilityNodeInfo root=getRootInActiveWindow();
  if(root==null||!"com.spotify.tv.android".contentEquals(String.valueOf(root.getPackageName()))){
   root=null;
   for(android.view.accessibility.AccessibilityWindowInfo window:getWindows()){
    if(window.getType()!=android.view.accessibility.AccessibilityWindowInfo.TYPE_APPLICATION)continue;
    AccessibilityNodeInfo candidate=window.getRoot();
    if(candidate!=null&&"com.spotify.tv.android".contentEquals(String.valueOf(candidate.getPackageName()))){root=candidate;break;}
   }
   if(root==null)return null;
  }
  return root;
 }
 private java.util.List<AccessibilityNodeInfo> visibleNodes(AccessibilityNodeInfo root){
  java.util.ArrayList<AccessibilityNodeInfo> nodes=new java.util.ArrayList<>();nodes.add(root);
  for(int i=0;i<nodes.size()&&i<240;i++){
   AccessibilityNodeInfo node=nodes.get(i);
   for(int j=0;j<node.getChildCount()&&nodes.size()<240;j++){
    AccessibilityNodeInfo child=node.getChild(j);if(child!=null)nodes.add(child);
   }
  }
  return nodes;
 }
 private boolean showsAd(java.util.List<AccessibilityNodeInfo> nodes){
  for(AccessibilityNodeInfo node:nodes){
   if(!node.isVisibleToUser())continue;
   if((node.getText()!=null&&SpotifyAdState.isAdLabel(node.getText().toString()))
       ||(node.getContentDescription()!=null&&SpotifyAdState.isAdLabel(node.getContentDescription().toString())))return true;
  }
  return false;
 }
 SpotifyScreen spotifyScreen(){
  AccessibilityNodeInfo root=spotifyRoot();
  if(root==null)return SpotifyScreen.UNAVAILABLE;
  return showsAd(visibleNodes(root))?SpotifyScreen.AD:SpotifyScreen.NORMAL;
 }
 // Compare only the mini player, never a title elsewhere in the results.
 volatile String selectedName="";
 String currentRecording(){
  AccessibilityNodeInfo root=spotifyRoot();
  if(root==null)return "";
  for(AccessibilityNodeInfo n:visibleNodes(root)){
   if(!"now_playing_bar".equals(n.getViewIdResourceName()))continue;
   String name="";
   for(int i=0;i<n.getChildCount();i++){
    AccessibilityNodeInfo child=n.getChild(i);
    if(child==null)continue;
    String value=clean(child.getText());
    if(value.isEmpty())continue;
    if(name.isEmpty())name=value;
    else return name+"|"+value;
   }
  }
  return "";
 }
 SongSelection matchSong(String query, boolean filtered, boolean dryRun){
  AccessibilityNodeInfo root=spotifyRoot();
  if(root==null)return SongSelection.WAITING;
  String q=clean(query);if(q.isEmpty())return SongSelection.WAITING;
  boolean field=false;
  boolean libraryTab=false;
  java.util.List<AccessibilityNodeInfo> all=visibleNodes(root);
  if(showsAd(all))return SongSelection.AD;
  if(dryRun)return SongSelection.WAITING;
  for(AccessibilityNodeInfo n:all){
    if("Your Library".equals(String.valueOf(n.getText())))libraryTab=true;
    if("android.widget.EditText".equals(String.valueOf(n.getClassName()))&&q.equals(clean(n.getText())))field=true;
  }
  if(!field)return libraryTab?SongSelection.SPOTIFY_READY:SongSelection.WAITING;
  if(!filtered){
   for(AccessibilityNodeInfo node:all){
    if(!clean(node.getText()).equals("songs")||!node.isVisibleToUser())continue;
    AccessibilityNodeInfo parent=node.getParent();
    if(parent!=null&&parent.isClickable()&&parent.performAction(AccessibilityNodeInfo.ACTION_CLICK))
     return SongSelection.FILTERED;
   }
   return SongSelection.WAITING;
  }
  for(AccessibilityNodeInfo node:all){
   if(!"android.widget.TextView".equals(String.valueOf(node.getClassName()))||!node.isVisibleToUser())continue;
   if(clean(node.getText()).equals("top results"))return SongSelection.WAITING;
  }
  for(AccessibilityNodeInfo node:all){
   if(!"android.widget.TextView".equals(String.valueOf(node.getClassName()))||!node.isVisibleToUser())continue;
   String displayTitle=String.valueOf(node.getText());
   String title=clean(displayTitle.replaceFirst("(?i)\\s+[-–—]\\s+from\\s+.*$","")
        .replaceFirst("(?i)\\s*[\\[(](?:with|feat\\.?|featuring|ft\\.?)\\s+[^)\\]]*[\\])]\\s*$",""));
   if(!q.equals(title)&&!q.startsWith(title+" ")){
    String base=clean(displayTitle.replaceFirst("\\s+[\\[(].*$",""));
    if(base.length()<5||!q.startsWith(base+" ")||title.matches(".*\\b(remix|mix|live|part|pt|ii|iii|[0-9]+|instrumental|karaoke|cover|tribute|slowed|sped up|version|acoustic|edit|demo|remaster|remastered)\\b.*"))continue;
    title=base;
   }
   if(title.isEmpty()||!(q.equals(title)||q.startsWith(title+" ")))continue;
   AccessibilityNodeInfo row=node.getParent();
   if(row==null||row.getChildCount()<2||row.getChildCount()>4)continue;
   AccessibilityNodeInfo subtitle=row.getChild(row.getChildCount()-1);
   if(subtitle==null||subtitle.equals(node)||subtitle.getText()==null)continue;
   String[] credits=subtitle.getText().toString().split("\u2022",-1);
   String metadata=clean(subtitle.getText()), artist=q.substring(title.length()).trim();
   if(metadata.isEmpty()||metadata.matches("^(single|album|playlist|ep) .*"))continue;
   String release=clean(credits[0]);
   if(release.startsWith(title+" ")&&release.substring(title.length()).trim().matches("^[0-9]+( .*)?$"))continue;
   if(!artist.isEmpty()&&!metadata.contains(artist))continue;
   if(metadata.matches(".*\\b(remix|karaoke|slowed|tribute|cover|mashup|instrumental)\\b.*"))continue;
   AccessibilityNodeInfo card=row.getParent();
   if(card!=null&&card.isVisibleToUser()&&card.isClickable()&&card.isEnabled()&&card.performAction(AccessibilityNodeInfo.ACTION_CLICK)){
    selectedName=clean(displayTitle);
    return SongSelection.PLAYED;
   }
  }
  return SongSelection.WAITING;
 }
}
