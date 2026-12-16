package main

import (
 "context"
 "encoding/json"
 "fmt"
 "log"
 "os"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "sync"
 "time"
)

type imdbCache struct {
 Movies map[string]*string `json:"movies"`
 TV map[string]*string `json:"tv"`
}
func (c imdbCache) bucket(i Item) map[string]*string {
 if i.Type == "tv" { return c.TV }; return c.Movies
}
func (c imdbCache) get(i Item) (*string,bool) { v,ok:=c.bucket(i)[i.ID]; return v,ok }
func (c imdbCache) put(i Item,v *string) { c.bucket(i)[i.ID]=v }
func loadIMDbCache(root string) (imdbCache,error) {
 c:=imdbCache{}
 b,e:=os.ReadFile(filepath.Join(root,"imdb-cache.json"))
 if e==nil { e=json.Unmarshal(b,&c) }
 if e!=nil && !os.IsNotExist(e) { return c,e }
 if c.Movies==nil { c.Movies=map[string]*string{} }; if c.TV==nil { c.TV=map[string]*string{} }
 return c,nil
}
func atomicJSON(path string,v any) error {
 b,e:=json.MarshalIndent(v,"","  "); if e!=nil{return e}; b=append(b,'\n')
 if old,e:=os.ReadFile(path); e==nil && string(old)==string(b){return nil}
 f,e:=os.CreateTemp(filepath.Dir(path),".imdb-*"); if e!=nil{return e}
 defer os.Remove(f.Name())
 e=f.Chmod(0644); if e==nil {_,e=f.Write(b)}; if e==nil {e=f.Sync()}; ce:=f.Close(); if e==nil {e=ce}; if e!=nil{return e}; return os.Rename(f.Name(),path)
}
func saveIMDbCache(root string,c imdbCache) error { return atomicJSON(filepath.Join(root,"imdb-cache.json"),c) }
func readCatalog(path string)([]Item,error){
 b,e:=os.ReadFile(path); if e!=nil{return nil,e}; var items []Item; e=json.Unmarshal(b,&items); return items,e
}
func enrichIMDb(ctx context.Context,a API,c Config,root string,refresh, live bool) error {
 cache,e:=loadIMDbCache(root); if e!=nil{return e}
 names:=make([]string,0,len(c.Lists)); for n:=range c.Lists {names=append(names,n)}; sort.Strings(names)
 if e:=checkWritable(root);e!=nil{return e}
 d:=&dashboard{live:live,imdb:true,total:len(names),start:time.Now()}
 defer func(){if d.lines>0 {d.clear();if live {fmt.Fprintln(os.Stderr,strings.Join(d.header(),"\n"))}}}()
 // Seed all selected catalogs before making requests.
 for _,n:=range names {
  items,e:=readCatalog(filepath.Join(root,c.Lists[n].Output)); if os.IsNotExist(e){continue}; if e!=nil{return e}
  if e:=checkWritable(filepath.Dir(filepath.Join(root,c.Lists[n].Output)));e!=nil{return e}
  for _,i:=range items {if i.IMDb!="" {cache.put(i,&i.IMDb)}}
 }
 if refresh {for _,m:=range []map[string]*string{cache.Movies,cache.TV}{for k,v:=range m{if v==nil{delete(m,k)}}}}
 if e:=saveIMDbCache(root,cache);e!=nil{return e}
 for _,n:=range names {
  path:=filepath.Join(root,c.Lists[n].Output)
  items,e:=readCatalog(path); if os.IsNotExist(e){log.Printf("%s: catalog missing, skipping",n);continue}; if e!=nil{return e}
  jobs:=make([]Item,0); seen:=map[string]bool{}
  for _,i:=range items {
   id,err:=strconv.Atoi(i.ID); if err!=nil || id<=0 || (i.Type!="movie" && i.Type!="tv"){return fmt.Errorf("%s: invalid item %s/%s",n,i.Type,i.ID)}
   k:=i.Type+":"+i.ID; if _,ok:=cache.get(i); !ok && !seen[k]{jobs=append(jobs,i);seen[k]=true}
  }
  before, resolved, negative, cached:=0,0,0,0
  for _,i:=range items {if i.IMDb!=""{before++};if v,ok:=cache.get(i);ok{cached++;if v!=nil{resolved++}else{negative++}}}
  if !live {log.Printf("%s: %d entries, %d cached, %d IMDb lookups",n,len(items),cached,len(jobs))}
  a.metrics=&metrics{}
  p:=newProgress(n,c.Workers,len(jobs),resolved,live,a.metrics,d)
  p.mu.Lock();p.imdb=true;p.cached=cached;p.negative=negative;p.entries=len(items);p.mu.Unlock()
  workCtx,cancel:=context.WithCancel(ctx)
  ch:=make(chan Item); var wg sync.WaitGroup; var mu sync.Mutex; var first, checkpoint error; done:=0
  for w:=0;w<c.Workers;w++ {wg.Add(1);go func(w int){defer wg.Done();for i:=range ch {
   id,_:=strconv.Atoi(i.ID);p.begin(w,Job{typ:i.Type,id:id})
   var ids struct { IMDb string `json:"imdb_id"` }
   err:=a.get(workCtx,"/"+i.Type+"/"+i.ID+"/external_ids",nil,&ids)
   mu.Lock()
   if err==nil {var v *string;if strings.HasPrefix(ids.IMDb,"tt") && len(ids.IMDb)>2 {v=&ids.IMDb;resolved++;p.item(w,resolved)}else{p.mu.Lock();p.negative++;p.mu.Unlock()};cache.put(i,v)} else if first==nil {first=err}
   p.finish(w,err)
   done++
   if done%1000==0 && checkpoint==nil {if err:=saveIMDbCache(root,cache);err!=nil {checkpoint=fmt.Errorf("IMDb cache checkpoint: %w",err);cancel()}}
   mu.Unlock()
  }}(w)}
 send:
  for _,i:=range jobs {select{case ch<-i:case <-workCtx.Done():break send}}
  close(ch);wg.Wait();cancel();p.close()
  if checkpoint!=nil{return checkpoint}
  if e:=saveIMDbCache(root,cache);e!=nil{return e}
  filled:=0;for j:=range items {if v,ok:=cache.get(items[j]);ok && v!=nil {items[j].IMDb=*v};if items[j].IMDb!=""{filled++}}
  if e:=atomicJSON(path,items);e!=nil{return e}
  d.complete(p,before,filled)
  if ctx.Err()!=nil{return ctx.Err()};if first!=nil{return first}
 }
 d.final()
 return nil
}

func checkWritable(dir string) error {
 f,e:=os.CreateTemp(dir,".imdb-preflight-*")
 if e!=nil{return fmt.Errorf("cannot write IMDb data in %s: %w",dir,e)}
 name:=f.Name()
 if e=f.Close();e!=nil{os.Remove(name);return e}
 return os.Remove(name)
}
