package service

import (
	"context"
	"droxy/config"
	"io"
	"log"
	"strings"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
)

type Container struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	Tag   string `json:"tag"`
}

func (c Container) CreateContainer(name string, imageName string, tag string) error {
	dc, err := config.EnsureDockerClient()
	if err != nil {
		return err
	}
	ref := imageName + ":" + tag
	containerConfig := &container.Config{Image: ref}

	if !config.HasImage(ref) {
		log.Println("[Info] Image not found locally, pulling from hub...")
		rc, err := dc.ImagePull(context.Background(), ref, image.PullOptions{})
		if err != nil {
			log.Println("[Error] Container image pull failed ", err)
			return err
		}
		// The pull only completes once the stream is fully consumed.
		_, err = io.Copy(io.Discard, rc)
		rc.Close()
		if err != nil {
			log.Println("[Error] Container image pull failed ", err)
			return err
		}
		CacheImage()
	}

	resp, err := dc.ContainerCreate(context.Background(), containerConfig, nil, nil, nil, name)
	if err != nil {
		log.Println("[Error] creating container ", err)
		return err
	}

	log.Println("Container created successfully with ID:", resp.ID)

	if err = dc.ContainerStart(context.Background(), resp.ID, container.StartOptions{}); err != nil {
		log.Println("[Error] starting container", err)
		return err
	}

	log.Println("Container started successfully")

	CacheContainer()
	return nil
}

func CacheContainer() {
	dc, err := config.EnsureDockerClient()
	if err != nil {
		log.Println("[Error]: docker unavailable:", err)
		return
	}
	containers, err := dc.ContainerList(context.Background(), container.ListOptions{All: true})
	if err != nil {
		log.Println("[Error]: Something wrong with get Container info ", err)
		return
	}

	cache := make(map[string]types.Container, len(containers))
	for _, ctr := range containers {
		if len(ctr.Names) == 0 {
			continue
		}
		cache[strings.TrimPrefix(ctr.Names[0], "/")] = ctr
	}
	config.SetContainers(cache)
	log.Println("[Info] Caching containers completed")
}

func CacheImage() {
	dc, err := config.EnsureDockerClient()
	if err != nil {
		log.Println("[Error]: docker unavailable:", err)
		return
	}
	images, err := dc.ImageList(context.Background(), image.ListOptions{All: true})
	if err != nil {
		log.Println("[Error]: Something wrong with get Image info ", err)
		return
	}
	var tags []string
	for _, img := range images {
		tags = append(tags, img.RepoTags...)
	}
	config.SetImages(tags)
	log.Println("[Info] Caching images completed")
}

func NewContainer() *Container {
	return &Container{}
}
