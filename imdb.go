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
func enrichIMDb(ctx context.Context,a API,c Config,root string,refresh bool) error {
 cache,e:=loadIMDbCache(root); if e!=nil{return e}
 names:=make([]string,0,len(c.Lists)); for n:=range c.Lists {names=append(names,n)}; sort.Strings(names)
 // Seed all selected catalogs before making requests.
 for _,n:=range names {
  items,e:=readCatalog(filepath.Join(root,c.Lists[n].Output)); if os.IsNotExist(e){continue}; if e!=nil{return e}
  for _,i:=range items {if i.IMDb!="" {cache.put(i,&i.IMDb)}}
 }
 if refresh {for _,m:=range []map[string]*string{cache.Movies,cache.TV}{for k,v:=range m{if v==nil{delete(m,k)}}}}
 for _,n:=range names {
  path:=filepath.Join(root,c.Lists[n].Output)
  items,e:=readCatalog(path); if os.IsNotExist(e){log.Printf("%s: catalog missing, skipping",n);continue}; if e!=nil{return e}
  jobs:=make([]Item,0); seen:=map[string]bool{}
  for _,i:=range items {
   id,err:=strconv.Atoi(i.ID); if err!=nil || id<=0 || (i.Type!="movie" && i.Type!="tv"){return fmt.Errorf("%s: invalid item %s/%s",n,i.Type,i.ID)}
   k:=i.Type+":"+i.ID; if _,ok:=cache.get(i); !ok && !seen[k]{jobs=append(jobs,i);seen[k]=true}
  }
  log.Printf("%s: %d entries, %d IMDb lookups",n,len(items),len(jobs))
  ch:=make(chan Item); var wg sync.WaitGroup; var mu sync.Mutex; var first error; done:=0
  started:=time.Now()
  for w:=0;w<c.Workers;w++ {wg.Add(1);go func(){defer wg.Done();for i:=range ch {
   var ids struct { IMDb string `json:"imdb_id"` }
   err:=a.get(ctx,"/"+i.Type+"/"+i.ID+"/external_ids",nil,&ids)
   mu.Lock()
   if err==nil {var v *string;if strings.HasPrefix(ids.IMDb,"tt") && len(ids.IMDb)>2 {v=&ids.IMDb};cache.put(i,v)} else if first==nil {first=err}
   done++
   if done%1000==0 {log.Printf("%s: %d/%d lookups (%s)",n,done,len(jobs),time.Since(started).Round(time.Second));if err:=saveIMDbCache(root,cache);err!=nil && first==nil{first=err}}
   mu.Unlock()
  }}()}
 send:
  for _,i:=range jobs {select{case ch<-i:case <-ctx.Done():break send}}
  close(ch);wg.Wait()
  if e:=saveIMDbCache(root,cache);e!=nil{return e}
  filled:=0;for j:=range items {if v,ok:=cache.get(items[j]);ok && v!=nil {items[j].IMDb=*v};if items[j].IMDb!=""{filled++}}
  if e:=atomicJSON(path,items);e!=nil{return e}
  log.Printf("%s: %d/%d with IMDb IDs",n,filled,len(items))
  if ctx.Err()!=nil{return ctx.Err()};if first!=nil{return first}
 }
 return nil
}
