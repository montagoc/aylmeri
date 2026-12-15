#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
static const char *html =
"<!doctype html><html><head><meta charset=utf-8><style>"
":root{color-scheme:dark}body{margin:0;font:14px/1.5 system-ui,sans-serif;background:#111417;color:#e6e8ea;display:grid;grid-template-columns:220px 1fr 280px;height:100vh}"
"nav,aside{background:#171b1f;border-right:1px solid #262c33;padding:14px}aside{border-left:1px solid #262c33;border-right:0}"
"main{padding:24px;overflow:auto}pre{background:#0c0e10;border:1px solid #262c33;border-radius:6px;padding:12px;font:13px/1.5 ui-monospace,monospace}"
".k{color:#7fb4ff}.s{color:#9ad08f}table{border-collapse:collapse;width:100%}td,th{border-bottom:1px solid #262c33;padding:6px 8px;text-align:left}"
"</style></head><body><nav><b>Aylmeri</b><p>Chat<br>Hosts<br>Tools<br>Evidence</p></nav><main><h2>WebKitGTK render spike</h2>"
"<p id=ua></p><p>Selectable text, <b>markdown-style</b> rendering and a code block:</p>"
"<pre><span class=k>func</span> main() { fmt.Println(<span class=s>\"hello\"</span>) }</pre>"
"<table><tr><th>Host</th><th>Port</th><th>Service</th></tr><tr><td>192.0.2.10</td><td>22/tcp</td><td>ssh</td></tr></table>"
"<svg width=300 height=80><line x1=40 y1=40 x2=240 y2=40 stroke=#5a8 stroke-width=2 /><circle cx=40 cy=40 r=14 fill=#1e2a26 stroke=#5a8 /><circle cx=240 cy=40 r=14 fill=#1e2a26 stroke=#5a8 /></svg>"
"<p id=dpr></p></main><aside>Inspector</aside>"
"<script>ua.textContent=navigator.userAgent;dpr.textContent='devicePixelRatio '+devicePixelRatio+' · '+innerWidth+'x'+innerHeight</script></body></html>";
int main(int argc,char**argv){gtk_init(&argc,&argv);
 GtkWidget*w=gtk_window_new(GTK_WINDOW_TOPLEVEL);gtk_window_set_title(GTK_WINDOW(w),"aylmeri-spike");
 gtk_window_set_default_size(GTK_WINDOW(w),1100,700);
 GtkWidget*v=webkit_web_view_new();gtk_container_add(GTK_CONTAINER(w),v);
 webkit_web_view_load_html(WEBKIT_WEB_VIEW(v),html,"aylmeri://app/");
 g_signal_connect(w,"destroy",G_CALLBACK(gtk_main_quit),NULL);gtk_widget_show_all(w);gtk_main();return 0;}
