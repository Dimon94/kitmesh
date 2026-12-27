package main
import (
 "encoding/json"
 "os"
 "github.com/Dimon94/kitmesh/internal/personal"
 "github.com/Dimon94/kitmesh/internal/registry"
)
func main(){
 r, err:= registry.New(personal.Locations{Home:os.Getenv("HOME"),ConfigDir:os.Getenv("XDG_CONFIG_HOME")}).Load()
 if err!=nil {panic(err)}
 if err=json.NewEncoder(os.Stdout).Encode(r.Observations);err!=nil {panic(err)}
}
