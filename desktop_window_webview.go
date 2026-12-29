//go:build linux && webview && cgo

package main

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include <stdlib.h>

static gboolean rigo_quit(gpointer unused) {
    (void)unused;
    gtk_main_quit();
    return G_SOURCE_REMOVE;
}

static void rigo_request_quit(void) {
    g_idle_add(rigo_quit, NULL);
}

static gboolean rigo_delete(GtkWidget *window, GdkEvent *event, gpointer view) {
    (void)window; (void)event;
    webkit_web_view_try_close(WEBKIT_WEB_VIEW(view));
    return TRUE;
}

static void rigo_close(WebKitWebView *view, gpointer window) {
    (void)view;
    gtk_widget_destroy(GTK_WIDGET(window));
}

static void rigo_destroy(GtkWidget *window, gpointer unused) {
    (void)window; (void)unused;
    if (gtk_main_level() > 0) gtk_main_quit();
}

static gboolean rigo_policy(WebKitWebView *view, WebKitPolicyDecision *decision,
                            WebKitPolicyDecisionType type, gpointer data) {
    (void)view;
    if (type == WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
        webkit_policy_decision_ignore(decision);
        return TRUE;
    }
    if (type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION) {
        WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(
            WEBKIT_NAVIGATION_POLICY_DECISION(decision));
        WebKitURIRequest *request = webkit_navigation_action_get_request(action);
        const char *uri = webkit_uri_request_get_uri(request);
        if (!uri || !g_str_equal(uri, (const char *)data)) {
            webkit_policy_decision_ignore(decision);
            return TRUE;
        }
    }
    return FALSE;
}

static int rigo_window(const char *url, const char *data_dir, const char *cache_dir) {
    if (!gtk_init_check(NULL, NULL)) return 0;
    GtkWidget *window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    GtkWidget *view;
    if (data_dir && cache_dir) {
        WebKitWebsiteDataManager *manager = webkit_website_data_manager_new(
            "base-data-directory", data_dir, "base-cache-directory", cache_dir, NULL);
        WebKitWebContext *context = webkit_web_context_new_with_website_data_manager(manager);
        view = webkit_web_view_new_with_context(context);
        g_object_unref(context);
        g_object_unref(manager);
    } else {
        view = webkit_web_view_new();
    }
    if (!window || !view) return 0;
    g_object_ref(window);
    gtk_window_set_title(GTK_WINDOW(window), "Rigo");
    gtk_window_set_default_size(GTK_WINDOW(window), 1200, 800);
    gtk_container_add(GTK_CONTAINER(window), view);
    g_signal_connect(window, "delete-event", G_CALLBACK(rigo_delete), view);
    g_signal_connect(window, "destroy", G_CALLBACK(rigo_destroy), NULL);
    g_signal_connect(view, "close", G_CALLBACK(rigo_close), window);
    g_signal_connect(view, "decide-policy", G_CALLBACK(rigo_policy), (gpointer)url);
    gtk_widget_show_all(window);
    webkit_web_view_load_uri(WEBKIT_WEB_VIEW(view), url);
    gtk_main();
    // Server shutdown can stop the loop without a window close event.
    gtk_widget_destroy(window);
    g_object_unref(window);
    return 1;
}
*/
import "C"

import (
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"unsafe"
)

func init() { runtime.LockOSThread() }

func nativeDesktopEnabled(forceApp bool) bool { return forceApp }

func serveApplication(server *http.Server, listener net.Listener, url string, launch, forceApp bool, shutdown func()) error {
	if !launch || !forceApp {
		return serveBrowser(server, listener, url, launch, forceApp)
	}
	served := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		C.rigo_request_quit()
		served <- err
	}()
	// The URI used for policy comparisons has the same canonical trailing slash
	// that WebKit applies to the server's root URL.
	uri := C.CString(url + "/")
	var dataDir, cacheDir *C.char
	if stateDirectoryName != ".rigo" {
		dataDir = C.CString(filepath.Join(stateDir(), "webkit-data"))
		cacheDir = C.CString(filepath.Join(stateDir(), "webkit-cache"))
		defer C.free(unsafe.Pointer(dataDir))
		defer C.free(unsafe.Pointer(cacheDir))
	}
	ok := C.rigo_window(uri, dataDir, cacheDir)
	shutdown()
	err := <-served
	C.free(unsafe.Pointer(uri))
	if ok == 0 {
		return fmt.Errorf("impossibile inizializzare la finestra GTK/WebKit")
	}
	return err
}
